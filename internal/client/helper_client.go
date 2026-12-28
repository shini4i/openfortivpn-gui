// Package client provides the client for communicating with the helper daemon.
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/shini4i/openfortivpn-gui/internal/helper/protocol"
	"github.com/shini4i/openfortivpn-gui/internal/helper/server"
	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

const (
	// DefaultTimeout for RPC calls.
	DefaultTimeout = 30 * time.Second
)

// ErrHelperNotAvailable is returned when the helper daemon is not running.
var ErrHelperNotAvailable = errors.New("helper daemon not available")

// ErrHelperConnectionLost is reported when the helper daemon's socket closes
// without the GUI asking for it. The client cannot recover: helper mode is
// chosen once at startup and the tunnel's real state is no longer observable.
var ErrHelperConnectionLost = errors.New("helper daemon connection lost")

// HelperClient implements vpn.VPNController by communicating with the helper daemon.
type HelperClient struct {
	socketPath string
	conn       net.Conn
	reader     *bufio.Reader

	mu            sync.RWMutex
	state         vpn.ConnectionState
	assignedIP    string
	interfaceName string
	// profileID is the profile the daemon reported at the last status handshake.
	profileID string
	// connectedSince is when the daemon's tunnel came up, from the same handshake.
	connectedSince time.Time
	onStateChange  func(old, new vpn.ConnectionState)
	onOutput       func(line string)
	onEvent        func(event *vpn.OutputEvent)
	onError        func(err error)

	// writeMu serializes NDJSON writes to prevent interleaved JSON lines
	writeMu sync.Mutex

	// Pending requests waiting for responses
	pendingMu sync.Mutex
	pending   map[string]chan *protocol.Response

	// Close channel
	closeChan chan struct{}
	closeOnce sync.Once
}

// NewHelperClient creates a new client connected to the helper daemon.
func NewHelperClient() (*HelperClient, error) {
	return NewHelperClientWithPath(server.DefaultSocketPath)
}

// NewHelperClientWithPath creates a new client connected to the helper daemon at the given path.
func NewHelperClientWithPath(socketPath string) (*HelperClient, error) {
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrHelperNotAvailable, err)
	}

	client := &HelperClient{
		socketPath: socketPath,
		conn:       conn,
		reader:     bufio.NewReader(conn),
		state:      vpn.StateDisconnected,
		pending:    make(map[string]chan *protocol.Response),
		closeChan:  make(chan struct{}),
	}

	// Start event reader goroutine
	go client.readLoop()

	// Sync initial state
	if err := client.syncState(); err != nil {
		if closeErr := client.Close(); closeErr != nil {
			slog.Warn("Failed to close client after sync error", "error", closeErr)
		}
		return nil, err
	}

	return client, nil
}

// IsHelperAvailable checks if the helper daemon is available.
func IsHelperAvailable() bool {
	return IsHelperAvailableAt(server.DefaultSocketPath)
}

// IsHelperAvailableAt checks if the helper daemon is available at the given path.
func IsHelperAvailableAt(socketPath string) bool {
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		return false
	}
	_ = conn.Close() // Error intentionally ignored; we only check connectivity
	return true
}

// Close closes the connection to the helper daemon.
func (c *HelperClient) Close() error {
	var closeErr error
	c.closeOnce.Do(func() {
		close(c.closeChan)
		if c.conn != nil {
			closeErr = c.conn.Close()
		}
	})
	return closeErr
}

// GetState returns the current connection state.
func (c *HelperClient) GetState() vpn.ConnectionState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.state
}

// GetAssignedIP returns the IP address assigned by the VPN server.
func (c *HelperClient) GetAssignedIP() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.assignedIP
}

// GetInterface returns the network interface name used by the VPN tunnel.
func (c *HelperClient) GetInterface() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.interfaceName
}

// detectInterface detects the VPN interface carrying assignedIP and records it.
func (c *HelperClient) detectInterface(assignedIP string) {
	vpn.DetectInterfaceForIP(assignedIP, func(iface string) bool {
		return c.storeInterfaceIfCurrent(assignedIP, iface)
	})
}

// storeInterfaceIfCurrent records iface as the tunnel interface unless the
// connection has moved on — a different address or the connection ending.
// Reports whether it stored the name.
func (c *HelperClient) storeInterfaceIfCurrent(assignedIP, iface string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.assignedIP != assignedIP || c.state.IsTerminal() {
		return false
	}
	c.interfaceName = iface
	return true
}

// CanConnect returns true if a connection can be initiated.
func (c *HelperClient) CanConnect() bool {
	return c.GetState().CanConnect()
}

// CanDisconnect returns true if a disconnection can be initiated.
func (c *HelperClient) CanDisconnect() bool {
	return c.GetState().CanDisconnect()
}

// Connect initiates a VPN connection.
func (c *HelperClient) Connect(ctx context.Context, p *profile.Profile, opts *vpn.ConnectOptions) error {
	if opts == nil {
		opts = &vpn.ConnectOptions{}
	}

	params := protocol.ConnectParams{
		ProfileID:          p.ID,
		Host:               p.Host,
		Port:               p.Port,
		Username:           p.Username,
		Password:           opts.Password,
		OTP:                opts.OTP,
		AuthMethod:         string(p.AuthMethod),
		Realm:              p.Realm,
		TrustedCert:        p.TrustedCert,
		ClientCertPath:     p.ClientCertPath,
		ClientKeyPath:      p.ClientKeyPath,
		SetDNS:             p.SetDNS,
		SetRoutes:          p.SetRoutes,
		HalfInternetRoutes: p.HalfInternetRoutes,
	}

	_, err := c.sendRequest(ctx, protocol.CommandConnect, params)
	return err
}

// Disconnect terminates the active VPN connection.
// If ctx is nil, a default timeout context will be used.
func (c *HelperClient) Disconnect(ctx context.Context) error {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), DefaultTimeout)
		defer cancel()
	}

	_, err := c.sendRequest(ctx, protocol.CommandDisconnect, struct{}{})
	return err
}

// SubmitOTP sends the one-time password the pending connection asked for.
func (c *HelperClient) SubmitOTP(otp string) error {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()

	_, err := c.sendRequest(ctx, protocol.CommandSubmitOTP, protocol.SubmitOTPParams{OTP: otp})
	return err
}

// OnStateChange registers a callback for state changes.
func (c *HelperClient) OnStateChange(callback func(old, new vpn.ConnectionState)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onStateChange = callback
}

// OnOutput registers a callback for output lines.
func (c *HelperClient) OnOutput(callback func(line string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onOutput = callback
}

// OnEvent registers a callback for VPN events.
func (c *HelperClient) OnEvent(callback func(event *vpn.OutputEvent)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onEvent = callback
}

// OnError registers a callback for errors.
func (c *HelperClient) OnError(callback func(err error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onError = callback
}

// syncState adopts the daemon's current status as the client's own. Addressing
// reported alongside a terminal state is dropped rather than trusted.
func (c *HelperClient) syncState() error {
	ctx, cancel := context.WithTimeout(context.Background(), DefaultTimeout)
	defer cancel()

	resp, err := c.sendRequest(ctx, protocol.CommandStatus, struct{}{})
	if err != nil {
		return err
	}

	var status protocol.StatusResult
	if err := json.Unmarshal(resp.Result, &status); err != nil {
		return fmt.Errorf("failed to parse status: %w", err)
	}

	// The daemon is a separate binary and may be an older build, so its
	// addressing is not trusted to be empty in a terminal state.
	c.mu.Lock()
	c.state = vpn.ConnectionState(status.State)
	c.profileID = status.ConnectedProfileID
	c.connectedSince = status.ConnectedSince
	live := !c.state.IsTerminal()
	if live {
		c.assignedIP = status.AssignedIP
	} else {
		c.assignedIP = ""
		c.interfaceName = ""
	}
	c.mu.Unlock()

	// If we restored a connected state with an assigned IP, detect the interface
	if live && status.AssignedIP != "" {
		go c.detectInterface(status.AssignedIP)
	}

	return nil
}

// InitialProfileID returns the profile of the tunnel the daemon already had up
// when this client connected, or an empty string if there was none.
func (c *HelperClient) InitialProfileID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.profileID
}

// InitialConnectedSince returns when that tunnel came up. It is zero if there was
// none, or if the daemon does not report the time.
func (c *HelperClient) InitialConnectedSince() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connectedSince
}

func (c *HelperClient) sendRequest(ctx context.Context, cmd protocol.Command, params any) (*protocol.Response, error) {
	id := uuid.New().String()

	req, err := protocol.NewRequest(id, cmd, params)
	if err != nil {
		return nil, err
	}

	// Create response channel
	respChan := make(chan *protocol.Response, 1)
	c.pendingMu.Lock()
	c.pending[id] = respChan
	c.pendingMu.Unlock()

	defer func() {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
	}()

	// Send request - serialize writes to prevent interleaved JSON lines
	c.writeMu.Lock()
	data, err := json.Marshal(req)
	if err != nil {
		c.writeMu.Unlock()
		return nil, err
	}
	data = append(data, '\n')

	_, writeErr := c.conn.Write(data)
	c.writeMu.Unlock()

	if writeErr != nil {
		return nil, fmt.Errorf("failed to send request: %w", writeErr)
	}

	// Wait for response
	select {
	case resp := <-respChan:
		if !resp.Success {
			if resp.Error != nil {
				return nil, fmt.Errorf("%s: %s", resp.Error.Code, resp.Error.Message)
			}
			return nil, errors.New("request failed with unknown error")
		}
		return resp, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closeChan:
		return nil, errors.New("client closed")
	}
}

func (c *HelperClient) readLoop() {
	for {
		select {
		case <-c.closeChan:
			return
		default:
		}

		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			if err != io.EOF && !errors.Is(err, net.ErrClosed) {
				slog.Error("Read error from helper", "error", err)
			}
			c.reportHelperLost()
			return
		}

		c.handleMessage(line)
	}
}

// reportHelperLost tears the client down after the helper's socket closed on
// its own. The daemon sends no disconnect event when it dies, so without this
// the GUI keeps showing the last known state for a tunnel that is gone. A
// shutdown the GUI asked for is not reported.
func (c *HelperClient) reportHelperLost() {
	select {
	case <-c.closeChan:
		return
	default:
	}

	c.mu.Lock()
	oldState := c.state
	// Failed, not Disconnected: the latter arms auto-reconnect, which would
	// dial through a socket that is already gone and never reach a terminal
	// state, leaving the GUI stuck on "Reconnecting".
	c.state = vpn.StateFailed
	c.assignedIP = ""
	c.interfaceName = ""
	onStateChange := c.onStateChange
	onError := c.onError
	c.mu.Unlock()

	slog.Error("Helper daemon connection lost", "socket", c.socketPath, "state", oldState)

	// Unblocks any in-flight request instead of leaving it to time out.
	if err := c.Close(); err != nil {
		slog.Warn("Failed to close client after losing the helper", "error", err)
	}

	// Nothing was up, so nothing failed: a helper that dies while the GUI is
	// idle is reported through onError alone.
	if onStateChange != nil && oldState != vpn.StateFailed && oldState != vpn.StateDisconnected {
		onStateChange(oldState, vpn.StateFailed)
	}
	if onError != nil {
		onError(ErrHelperConnectionLost)
	}
}

func (c *HelperClient) handleMessage(data []byte) {
	// Try to determine message type
	var msg struct {
		Type protocol.MessageType `json:"type"`
		ID   string               `json:"id,omitempty"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		slog.Warn("Invalid message from helper", "error", err)
		return
	}

	switch msg.Type {
	case protocol.MessageTypeResponse:
		var resp protocol.Response
		if err := json.Unmarshal(data, &resp); err != nil {
			slog.Warn("Invalid response from helper", "error", err)
			return
		}
		c.handleResponse(&resp)

	case protocol.MessageTypeEvent:
		var event protocol.Event
		if err := json.Unmarshal(data, &event); err != nil {
			slog.Warn("Invalid event from helper", "error", err)
			return
		}
		c.handleEvent(&event)

	default:
		// Log unknown message types for debugging (forward compatibility).
		// Truncate at a rune boundary to avoid splitting multi-byte UTF-8
		// characters, which would produce invalid UTF-8 in structured logs.
		truncatedData := string(data)
		if len(truncatedData) > 200 {
			s := truncatedData[:200]
			for len(s) > 0 && !utf8.ValidString(s) {
				s = s[:len(s)-1]
			}
			truncatedData = s + "..."
		}
		slog.Warn("Unknown message type from helper",
			"type", msg.Type,
			"data", truncatedData)
	}
}

func (c *HelperClient) handleResponse(resp *protocol.Response) {
	c.pendingMu.Lock()
	ch, ok := c.pending[resp.ID]
	c.pendingMu.Unlock()

	if !ok {
		// The waiter timed out or the helper sent a duplicate/unsolicited ID.
		slog.Warn("Dropping response with no pending request", "id", resp.ID)
		return
	}

	select {
	case ch <- resp:
	default:
		slog.Warn("Dropping duplicate response for pending request", "id", resp.ID)
	}
}

func (c *HelperClient) handleEvent(event *protocol.Event) {
	switch event.Name {
	case protocol.EventStateChange:
		var data protocol.StateChangeData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			slog.Warn("Invalid state change event", "error", err)
			return
		}
		newState := vpn.ConnectionState(data.To)

		c.mu.Lock()
		oldState := c.state
		c.state = newState
		// No tunnel, no addressing: the interface.go contract says both read
		// empty unless connected, and a failed tunnel is just as gone as a
		// disconnected one.
		if newState.IsTerminal() {
			c.assignedIP = ""
			c.interfaceName = ""
		}
		callback := c.onStateChange
		c.mu.Unlock()

		if callback != nil {
			callback(oldState, newState)
		}

	case protocol.EventOutput:
		var data protocol.OutputData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			slog.Warn("Invalid output event", "error", err)
			return
		}
		c.mu.RLock()
		callback := c.onOutput
		c.mu.RUnlock()

		if callback != nil {
			callback(data.Line)
		}

	case protocol.EventVPN:
		var data protocol.VPNEventData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			slog.Warn("Invalid VPN event", "error", err)
			return
		}

		// Update assigned IP if this is a got_ip event
		if data.EventType == string(vpn.EventGotIP) {
			if ip, ok := data.Data["ip"]; ok {
				// The daemon's events are unordered, so this can arrive after
				// the tunnel has already ended. Read the state and write the
				// address in one critical section, or a state change landing
				// between them resurrects a dead tunnel's addressing.
				c.mu.Lock()
				live := !c.state.IsTerminal()
				if live {
					c.assignedIP = ip
				}
				c.mu.Unlock()

				// Detect the interface in background since it may take a moment to appear.
				if live {
					go c.detectInterface(ip)
				}
			}
		}

		c.mu.RLock()
		callback := c.onEvent
		c.mu.RUnlock()

		if callback != nil {
			callback(&vpn.OutputEvent{
				Type:    vpn.EventType(data.EventType),
				Message: data.Message,
				Data:    data.Data,
			})
		}

	case protocol.EventError:
		var data protocol.ErrorData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			slog.Warn("Invalid error event", "error", err)
			return
		}
		c.mu.RLock()
		callback := c.onError
		c.mu.RUnlock()

		if callback != nil {
			callback(errors.New(data.Message))
		}
	}
}

// Ensure HelperClient implements VPNController interface.
var _ vpn.VPNController = (*HelperClient)(nil)
