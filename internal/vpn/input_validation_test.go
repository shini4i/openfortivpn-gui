package vpn

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
)

// TestValidOTP verifies OTP format validation. Most authenticators produce
// 6-digit codes, but FortiToken hardware, SMS tokens and YubiKeys can be longer
// and alphanumeric, so the validator must not reject them.
func TestValidOTP(t *testing.T) {
	tests := []struct {
		name  string
		otp   string
		valid bool
	}{
		{"standard 6-digit TOTP", "123456", true},
		{"4-digit code", "1234", true},
		{"8-digit code", "12345678", true},
		{"alphanumeric token", "a1b2c3d4", true},
		{"uppercase alphanumeric token", "FTK2A4X9", true},
		{"16-character token", strings.Repeat("a1", 8), true},
		{"24-character YubiKey token", "uknd12345678910111213145", true},
		{"44-character YubiKey token", strings.Repeat("cbdefghijkln", 3) + "rtuvcbde", true},
		{"longest openfortivpn reads with its newline", strings.Repeat("1", 63), true},
		{"too short", "123", false},
		{"too long", strings.Repeat("1", 64), false},
		{"empty", "", false},
		{"contains space", "123 456", false},
		{"contains newline", "123\n456", false},
		{"contains carriage return", "123\r456", false},
		{"contains NUL", "123\x00456", false},
		{"trailing newline", "123456\n", false},
		{"contains shell metacharacter", "123;rm", false},
		{"contains unicode", "12345ä", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, ValidOTP(tt.otp))
		})
	}
}

// TestConnect_RejectsMalformedCredentials verifies that credentials which
// would break the line-based stdin protocol, or flood the pipe, are refused
// before any process starts.
func TestConnect_RejectsMalformedCredentials(t *testing.T) {
	p := &profile.Profile{
		ID: "550e8400-e29b-41d4-a716-446655440000", Name: "t", Host: "vpn.example.com",
		Port: 443, Username: "u", AuthMethod: profile.AuthMethodOTP,
	}
	tests := []struct {
		name string
		opts ConnectOptions
	}{
		{"password with newline", ConnectOptions{Password: "sec\nret"}},
		{"password with carriage return", ConnectOptions{Password: "sec\rret"}},
		{"password with NUL", ConnectOptions{Password: "sec\x00ret"}},
		{"password too long", ConnectOptions{Password: strings.Repeat("p", maxPasswordLength+1)}},
		{"malformed OTP", ConnectOptions{Password: "secret", OTP: "12\n34"}},
		{"OTP too long", ConnectOptions{Password: "secret", OTP: strings.Repeat("1", 64)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewController("/nonexistent/openfortivpn", WithDirectMode())

			err := c.Connect(context.Background(), p, &tt.opts)

			require.Error(t, err)
			assert.Equal(t, StateDisconnected, c.GetState(), "no attempt may start")
		})
	}
}

func TestValidPassword(t *testing.T) {
	tests := []struct {
		name     string
		password string
		valid    bool
	}{
		{"ordinary password", "correct horse battery staple!", true},
		{"empty", "", false},
		// openfortivpn reads at most PASSWORD_SIZE (256) bytes, the newline included.
		{"255 bytes", strings.Repeat("p", 255), true},
		{"256 bytes", strings.Repeat("p", 256), false},
		{"254 bytes of multibyte characters", strings.Repeat("é", 127), true},
		{"255 bytes ending in multibyte characters", strings.Repeat("é", 127) + "p", true},
		{"256 bytes of multibyte characters", strings.Repeat("é", 128), false},
		{"newline", "sec\nret", false},
		{"trailing newline", "secret\n", false},
		{"carriage return", "sec\rret", false},
		{"NUL", "sec\x00ret", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.valid, ValidPassword(tt.password))
		})
	}
}

func TestValidateCredentials_AcceptsWellFormed(t *testing.T) {
	tests := []struct {
		name string
		opts ConnectOptions
	}{
		{"longest accepted password", ConnectOptions{Password: strings.Repeat("p", maxPasswordLength)}},
		{"no credentials", ConnectOptions{}},
		{"password and OTP", ConnectOptions{Password: "secret", OTP: "123456"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NoError(t, validateCredentials(&tt.opts))
		})
	}
}
