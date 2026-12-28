package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/shini4i/openfortivpn-gui/internal/reconnect"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

// newReconnectWindow returns a window whose last connected profile is
// connected, with the controller in the given state.
func newReconnectWindow(state vpn.ConnectionState, connected *profile.Profile) *MainWindow {
	rm := reconnect.NewManager(reconnect.Config{MaxAttempts: 3, DelaySeconds: 60}, func(func()) {})
	rm.StoreConnectedProfile(connected)
	w := &MainWindow{deps: &MainWindowDeps{
		// Listing fails so that a delete stops before it rebuilds the GTK list.
		ProfileStore:     &fakeProfileStore{listErr: errors.New("not listed")},
		KeyringStore:     &fakeKeyring{},
		VPNController:    &fakeController{state: state},
		ReconnectManager: rm,
	}}
	w.profileList = &ProfileList{}
	w.presentError = func(string, string) {}
	w.showSavedProfile = func(*profile.Profile, bool) {}
	return w
}

func reconnectProfile(autoReconnect bool) *profile.Profile {
	return &profile.Profile{ID: "a", AuthMethod: profile.AuthMethodSAML, AutoReconnect: autoReconnect}
}

// drops reports whether losing the tunnel now would start a reconnect.
func drops(w *MainWindow) bool {
	return w.deps.ReconnectManager.ShouldReconnect(vpn.StateConnected, vpn.StateDisconnected)
}

func TestReconnect_FollowsProfileChanges(t *testing.T) {
	turnOff := func(w *MainWindow) { assert.NoError(t, w.persistProfile(reconnectProfile(false))) }
	useOTP := func(w *MainWindow) {
		p := reconnectProfile(true)
		p.AuthMethod = profile.AuthMethodOTP
		assert.NoError(t, w.persistProfile(p))
	}
	remove := func(w *MainWindow) { w.performDeleteProfile(reconnectProfile(true)) }

	for name, change := range map[string]func(*MainWindow){
		"auto reconnect turned off": turnOff, "switched to OTP": useOTP, "deleted": remove,
	} {
		t.Run(name+" while connected", func(t *testing.T) {
			w := newReconnectWindow(vpn.StateConnected, reconnectProfile(true))

			change(w)

			assert.False(t, drops(w))
		})

		t.Run(name+" while a reconnect is waiting", func(t *testing.T) {
			w := newReconnectWindow(vpn.StateDisconnected, reconnectProfile(true))
			w.deps.Tray = NewTrayIcon()
			w.deps.Tray.SetState(vpn.StateReconnecting)
			w.deps.ReconnectManager.StartReconnect()

			change(w)

			assert.Zero(t, w.deps.ReconnectManager.GetAttemptCount(), "the pending attempt must be cancelled")
			assert.Equal(t, vpn.StateDisconnected, trayState(w.deps.Tray))
		})
	}

	t.Run("another edit keeps a waiting reconnect", func(t *testing.T) {
		w := newReconnectWindow(vpn.StateDisconnected, reconnectProfile(true))
		w.deps.ReconnectManager.StartReconnect()
		defer w.deps.ReconnectManager.Cancel()

		assert.NoError(t, w.persistProfile(reconnectProfile(true)))

		assert.Equal(t, 1, w.deps.ReconnectManager.GetAttemptCount())
	})
}

// The tray and auto-connect start a connection without checking the state, and
// a tunnel can already be up when they do.
func TestTriggerConnect_IgnoredWhileTunnelIsUp(t *testing.T) {
	var shown []string
	controller := &fakeController{state: vpn.StateConnected}
	w := &MainWindow{
		deps:            &MainWindowDeps{VPNController: controller},
		selectedProfile: reconnectProfile(true),
	}
	w.presentError = func(_, message string) { shown = append(shown, message) }

	w.triggerConnect()

	assert.Zero(t, controller.connects)
	assert.Empty(t, shown)
}

func TestShowInitialState_AdoptsProfileOfExistingTunnel(t *testing.T) {
	office := reconnectProfile(true)
	office.Name = "Office"

	newWindow := func(state vpn.ConnectionState, stored *profile.Profile) *MainWindow {
		return &MainWindow{
			deps: &MainWindowDeps{
				ProfileStore:     &fakeProfileStore{loaded: stored},
				VPNController:    adoptedController{&fakeController{state: state}},
				ReconnectManager: reconnect.NewManager(reconnect.DefaultConfig(), nil),
				Tray:             NewTrayIcon(),
				InitialProfileID: "a",
			},
			profileList:     &ProfileList{},
			statusDisplay:   &StatusDisplay{}, // redraws are only queued
			selectedProfile: &profile.Profile{ID: "b", Name: "Home"},
		}
	}

	t.Run("the tunnel is reported and reconnected as its own profile", func(t *testing.T) {
		w := newWindow(vpn.StateConnected, office)
		w.showInitialState()

		assert.Equal(t, "Office", w.activeProfileName())
		assert.Equal(t, "Office", w.statusDisplay.profileName)
		assert.Equal(t, "a", w.profileList.connectedID)
		_, trayName, _ := w.deps.Tray.snapshot()
		assert.Equal(t, "Office", trayName)
		assert.True(t, drops(w))
	})

	t.Run("a profile that no longer exists stays unknown", func(t *testing.T) {
		w := newWindow(vpn.StateConnected, nil)
		w.showInitialState()

		assert.Nil(t, w.connectingProfile)
		assert.False(t, drops(w))
	})

	t.Run("no tunnel", func(t *testing.T) {
		w := newWindow(vpn.StateDisconnected, office)
		w.showInitialState()

		assert.Nil(t, w.connectingProfile)
	})
}
