package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/reconnect"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

// runInline makes w run background and main-thread work synchronously.
func runInline(w *MainWindow) {
	w.runInBackground = func(fn func()) { fn() }
	w.scheduleOnMain = func(fn func()) { fn() }
}

func TestDisconnect_DoesNotBlockTheMainThread(t *testing.T) {
	ctrl := &fakeController{state: vpn.StateConnected, disconnectErr: errors.New("authentication cancelled")}
	var background, main []func()
	var shown []string
	w := &MainWindow{
		deps:            &MainWindowDeps{VPNController: ctrl},
		runInBackground: func(fn func()) { background = append(background, fn) },
		scheduleOnMain:  func(fn func()) { main = append(main, fn) },
		presentError:    func(_, message string) { shown = append(shown, message) },
	}

	w.disconnect()
	w.disconnect()

	assert.Zero(t, ctrl.disconnects, "the main thread must not wait for openfortivpn to stop")
	if !assert.Len(t, background, 1, "a second request must not start another disconnect") {
		return
	}

	background[0]()
	assert.Equal(t, 1, ctrl.disconnects)
	assert.Empty(t, shown, "dialogs belong on the main thread")

	main[0]()
	assert.Equal(t, []string{"authentication cancelled"}, shown)

	w.disconnect()
	assert.Len(t, background, 2, "a failed disconnect can be tried again")
}

// The tunnel can change state while its disconnect is still in progress.
func TestDisconnect_StateChangesWhileInProgress(t *testing.T) {
	newWindow := func(state vpn.ConnectionState) (*MainWindow, *fakeController) {
		ctrl := &fakeController{state: state}
		mgr := reconnect.NewManager(reconnect.DefaultConfig(), func(func()) {})
		mgr.StoreConnectedProfile(reconnectProfile(true))
		w := &MainWindow{
			deps:            &MainWindowDeps{VPNController: ctrl, ReconnectManager: mgr},
			statusDisplay:   &StatusDisplay{}, // redraws are only queued
			statsDisplay:    &StatsDisplay{},
			runInBackground: func(func()) {}, // the disconnect never finishes
			scheduleOnMain:  func(fn func()) { fn() },
		}
		return w, ctrl
	}

	t.Run("a tunnel that comes up late is not reconnected", func(t *testing.T) {
		w, _ := newWindow(vpn.StateConnecting)
		w.disconnect()

		w.handleStateChange(vpn.StateConnecting, vpn.StateConnected)

		assert.False(t, drops(w))
	})

	t.Run("connecting waits for the disconnect to finish", func(t *testing.T) {
		w, ctrl := newWindow(vpn.StateConnected)
		var shown []string
		w.presentError = func(_, message string) { shown = append(shown, message) }
		w.disconnect()
		ctrl.state = vpn.StateDisconnected

		w.triggerConnect()

		assert.Empty(t, shown, "no profile is selected, so an attempt to connect would report that")
	})
}
