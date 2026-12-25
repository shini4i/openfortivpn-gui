package vpn

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScanLinesAndPrompts(t *testing.T) {
	// The prompt has no newline: nothing follows it until a token is sent.
	s := bufio.NewScanner(strings.NewReader("VPN account password: INFO:   Connected to gateway.\nTwo-factor authentication token: "))
	s.Split(scanLinesAndPrompts)

	var got []string
	for s.Scan() {
		got = append(got, s.Text())
	}
	assert.Len(t, got, 2)
	assert.Equal(t, EventOTPRequired, ParseLine(got[1]).Type)

	advance, token, err := scanLinesAndPrompts([]byte("Two-factor authentication token: "), false)
	assert.NoError(t, err)
	assert.Positive(t, advance, "prompt must be returned before EOF")
	assert.NotEmpty(t, token)

	advance, token, _ = scanLinesAndPrompts([]byte("INFO:   Connec"), false)
	assert.Zero(t, advance)
	assert.Nil(t, token)
}

func TestSubmitOTP_NoPendingConnection(t *testing.T) {
	c := NewController("openfortivpn")
	assert.Error(t, c.SubmitOTP("123456"))
	assert.Error(t, c.SubmitOTP("12\n34"))
}

// The fake behaves like openfortivpn against a gateway that emails the token:
// it asks for it only after the password, and without a trailing newline.
func TestController_SubmitOTPAfterPrompt(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "openfortivpn")
	require.NoError(t, os.WriteFile(fake, []byte(`#!/bin/sh
printf 'VPN account password: '
read -r password
echo 'INFO:   Connected to gateway.'
printf 'Two-factor authentication token: '
read -r token
[ "$password:$token" = "secret:123456" ] && echo 'INFO:   Tunnel is up and running.'
exec sleep 30
`), 0o700))

	c := NewController(fake, WithDirectMode())
	prompted := make(chan struct{})
	connected := make(chan struct{})
	c.OnEvent(func(e *OutputEvent) {
		if e.Type == EventOTPRequired {
			close(prompted)
		}
	})
	c.OnStateChange(func(_, state ConnectionState) {
		if state == StateConnected {
			close(connected)
		}
	})

	p := &profile.Profile{
		ID: "550e8400-e29b-41d4-a716-446655440000", Name: "t", Host: "vpn.example.com",
		Port: 443, Username: "u", AuthMethod: profile.AuthMethodOTP,
	}
	require.NoError(t, c.Connect(context.Background(), p, &ConnectOptions{Password: "secret"}))
	defer func() { assert.NoError(t, c.Disconnect(context.Background())) }()

	select {
	case <-prompted:
	case <-time.After(5 * time.Second):
		t.Fatal("no OTP prompt event")
	}
	assert.Error(t, c.SubmitOTP(strings.Repeat("1", maxOTPLength+1)))
	require.NoError(t, c.SubmitOTP("123456"))
	assert.Error(t, c.SubmitOTP("123456"), "one answer per prompt")

	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("tunnel did not come up")
	}
}

func TestScanLinesAndPrompts_LongUnterminatedLine(t *testing.T) {
	data := []byte(strings.Repeat("x", 4*promptTailSize) + " Two-factor authentication token: ")

	advance, token, err := scanLinesAndPrompts(data, false)

	require.NoError(t, err)
	assert.Equal(t, len(data), advance)
	assert.Equal(t, data, token)
}
