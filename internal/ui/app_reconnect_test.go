package ui

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

func TestApp_ReconnectConnect(t *testing.T) {
	p := &profile.Profile{ID: "p", AuthMethod: profile.AuthMethodPassword}

	t.Run("starts a fresh attempt", func(t *testing.T) {
		c := &fakeController{state: vpn.StateDisconnected}
		w := &MainWindow{otpRequested: true}
		a := &App{window: w, vpnController: c}

		assert.NoError(t, a.reconnectConnect(context.Background(), p, "secret"))

		assert.Equal(t, 1, c.connects)
		assert.Same(t, p, w.connectingProfile)
		assert.False(t, w.otpRequested, "a token asked for by an earlier attempt must be forgotten")
	})

	t.Run("refused connect releases the profile", func(t *testing.T) {
		c := &fakeController{state: vpn.StateDisconnected, connectErr: errors.New("busy")}
		w := &MainWindow{}
		a := &App{window: w, vpnController: c}

		assert.Error(t, a.reconnectConnect(context.Background(), p, "secret"))

		assert.Nil(t, w.connectingProfile)
	})

	t.Run("no window", func(t *testing.T) {
		c := &fakeController{state: vpn.StateDisconnected}
		a := &App{vpnController: c}

		assert.NoError(t, a.reconnectConnect(context.Background(), p, "secret"))
		assert.Equal(t, 1, c.connects)
	})
}
