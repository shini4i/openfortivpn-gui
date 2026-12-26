package ui

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/stats"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

type adoptedController struct{ *fakeController }

func (adoptedController) GetAssignedIP() string { return "10.0.0.2" }

func (adoptedController) GetInterface() string { return "lo" }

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

func TestShowInitialState_StartsStatsOnlyForAnExistingTunnel(t *testing.T) {
	for state, want := range map[vpn.ConnectionState]bool{vpn.StateConnected: true, vpn.StateDisconnected: false} {
		collector := stats.NewCollector(time.Hour)
		w := &MainWindow{
			deps: &MainWindowDeps{
				VPNController:  adoptedController{&fakeController{state: state}},
				StatsCollector: collector,
			},
			statsDisplay: &StatsDisplay{}, // updates are only queued, never run here
		}

		w.showInitialState()

		if want {
			assert.Eventually(t, collector.IsRunning, time.Second, 10*time.Millisecond)
			collector.Stop()
		} else {
			assert.False(t, collector.IsRunning())
		}
	}
}

func TestTrayRedraw_ConcurrentStateChangesEndOnTheLatest(t *testing.T) {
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
