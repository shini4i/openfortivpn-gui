package ui

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/openfortivpn-gui/internal/stats"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

type adoptedController struct{ *fakeController }

func (adoptedController) GetAssignedIP() string { return "10.0.0.2" }

func (adoptedController) GetInterface() string { return "lo" }

func TestShowInitialState_TrayShowsExistingTunnel(t *testing.T) {
	tests := []struct {
		name   string
		daemon vpn.ConnectionState
		before vpn.ConnectionState
		want   vpn.ConnectionState
	}{
		{"connected tunnel", vpn.StateConnected, vpn.StateDisconnected, vpn.StateConnected},
		{"tunnel still connecting", vpn.StateConnecting, vpn.StateDisconnected, vpn.StateConnecting},
		{"no tunnel", vpn.StateDisconnected, vpn.StateConnected, vpn.StateDisconnected},
		// A failure left over from an earlier session has no error to explain it.
		{"stale failure shows as disconnected", vpn.StateFailed, vpn.StateConnected, vpn.StateDisconnected},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tray := NewTrayIcon()
			tray.SetState(tt.before)
			w := &MainWindow{deps: &MainWindowDeps{
				VPNController: adoptedController{&fakeController{state: tt.daemon}},
				Tray:          tray,
			}}

			w.showInitialState()

			assert.Equal(t, tt.want, trayState(tray))
		})
	}
}

func TestTrayOnReady_ShowsStateSetBeforeTheMenuExisted(t *testing.T) {
	tray := NewTrayIcon()
	defer close(tray.done)
	tray.SetState(vpn.StateConnected)

	tray.onReady()

	_, _, menu := tray.snapshot()
	assert.Contains(t, menu.status.String(), "Status: Connected")
}

func TestShowInitialState_StartsStatsOnlyForAnExistingTunnel(t *testing.T) {
	tests := []struct {
		name   string
		daemon vpn.ConnectionState
		want   bool
	}{
		{"connected tunnel", vpn.StateConnected, true},
		{"no tunnel", vpn.StateDisconnected, false},
		{"stale failure", vpn.StateFailed, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.want {
				if _, err := os.Stat("/sys/class/net/lo/statistics/rx_bytes"); err != nil {
					t.Skip("loopback sysfs statistics not available")
				}
			}
			collector := stats.NewCollector(time.Hour)
			w := &MainWindow{
				deps: &MainWindowDeps{
					VPNController:  adoptedController{&fakeController{state: tt.daemon}},
					StatsCollector: collector,
				},
				statsDisplay: &StatsDisplay{}, // updates are only queued, never run here
			}

			w.showInitialState()

			if tt.want {
				assert.Eventually(t, collector.IsRunning, time.Second, 10*time.Millisecond)
				collector.Stop()
			} else {
				assert.False(t, collector.IsRunning())
			}
		})
	}
}

// Overlapping redraws must neither deadlock nor leave the menu showing a state
// other than the stored one.
func TestTrayRedraw_ConcurrentStateChangesDoNotDeadlock(t *testing.T) {
	tray := NewTrayIcon()
	defer close(tray.done)
	tray.onReady()

	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tray.SetState([]vpn.ConnectionState{vpn.StateConnected, vpn.StateDisconnected}[i%2])
		}()
	}
	wg.Wait()

	state, _, menu := tray.snapshot()
	want := map[vpn.ConnectionState]string{vpn.StateConnected: "Status: Connected", vpn.StateDisconnected: "Status: Disconnected"}
	assert.Contains(t, menu.status.String(), want[state])
}

func TestShowInitialState_ExistingTunnelKeepsItsSessionTime(t *testing.T) {
	if _, err := os.Stat("/sys/class/net/lo/statistics/rx_bytes"); err != nil {
		t.Skip("loopback sysfs statistics not available")
	}
	collector := stats.NewCollector(10 * time.Millisecond)
	defer collector.Stop()
	w := &MainWindow{
		deps: &MainWindowDeps{
			VPNController:         adoptedController{&fakeController{state: vpn.StateConnected}},
			StatsCollector:        collector,
			InitialConnectedSince: time.Now().Add(-time.Hour),
		},
		statsDisplay: &StatsDisplay{}, // updates are only queued, never run here
	}

	w.showInitialState()

	require.Eventually(t, collector.IsRunning, time.Second, 10*time.Millisecond)
	durations := make(chan time.Duration, 100)
	collector.OnStats(func(s stats.NetworkStats) { durations <- s.Duration })
	select {
	case d := <-durations:
		assert.GreaterOrEqual(t, d, time.Hour)
	case <-time.After(time.Second):
		t.Fatal("no stats were reported")
	}
}
