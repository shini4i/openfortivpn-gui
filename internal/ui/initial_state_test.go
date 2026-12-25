package ui

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

type adoptedController struct{ *fakeController }

func (adoptedController) GetAssignedIP() string { return "10.0.0.2" }

func TestShowInitialState_TrayShowsExistingTunnel(t *testing.T) {
	for _, state := range []vpn.ConnectionState{vpn.StateConnected, vpn.StateDisconnected} {
		w := &MainWindow{deps: &MainWindowDeps{
			VPNController: adoptedController{&fakeController{state: state}},
			Tray:          NewTrayIcon(),
		}}

		w.showInitialState()

		assert.Equal(t, state, trayState(w.deps.Tray))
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
