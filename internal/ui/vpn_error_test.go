package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
)

// fakeErrorDialog records what a VPN error dialog shows.
type fakeErrorDialog struct {
	body    string
	dismiss func()
}

func (d *fakeErrorDialog) SetBody(body string) { d.body = body }

func newErrorWindow() (*MainWindow, *[]*fakeErrorDialog) {
	var dialogs []*fakeErrorDialog
	w := &MainWindow{
		deps:           &MainWindowDeps{},
		scheduleOnMain: func(fn func()) { fn() },
	}
	w.presentVPNError = func(message string, onDismissed func()) vpnErrorDialog {
		d := &fakeErrorDialog{body: message, dismiss: onDismissed}
		dialogs = append(dialogs, d)
		return d
	}
	return w, &dialogs
}

func reportLines(w *MainWindow, lines ...string) {
	for _, line := range lines {
		w.handleError(errors.New(line))
	}
}

// openfortivpn reports one failure over several ERROR lines, then prints the
// same block again when it fails to log out.
func TestMainWindow_HandleError_OneDialogPerFailure(t *testing.T) {
	block := []string{"validation failed, rerun with:", "--trusted-cert 4daa", "subject:", "CN=gw", "issuer:", "CN=gw"}
	const want = "validation failed, rerun with:\n--trusted-cert 4daa\nsubject:\nCN=gw\nissuer:\nCN=gw"

	t.Run("lines share one dialog and a repeated block adds nothing", func(t *testing.T) {
		w, dialogs := newErrorWindow()
		reportLines(w, block...)
		reportLines(w, block...)

		if assert.Len(t, *dialogs, 1) {
			assert.Equal(t, want, (*dialogs)[0].body)
		}
	})

	t.Run("a block repeated after the dialog was dismissed stays quiet", func(t *testing.T) {
		w, dialogs := newErrorWindow()
		reportLines(w, block...)
		(*dialogs)[0].dismiss()
		reportLines(w, block...)

		assert.Len(t, *dialogs, 1)
	})

	t.Run("a line repeated straight away is shown once", func(t *testing.T) {
		w, dialogs := newErrorWindow()
		reportLines(w, "the client key is encrypted", "PEM lib", "PEM lib")

		assert.Equal(t, "the client key is encrypted\nPEM lib", (*dialogs)[0].body)
	})

	t.Run("a new error after dismissal gets its own dialog", func(t *testing.T) {
		w, dialogs := newErrorWindow()
		reportLines(w, block...)
		(*dialogs)[0].dismiss()
		reportLines(w, "helper connection lost", "restart it")

		if assert.Len(t, *dialogs, 2) {
			assert.Equal(t, "helper connection lost\nrestart it", (*dialogs)[1].body)
		}
	})

	t.Run("the next attempt reports the same failure again", func(t *testing.T) {
		w, dialogs := newErrorWindow()
		reportLines(w, block...)
		w.trackAttempt(&profile.Profile{ID: "id", Name: "next"})
		reportLines(w, block...)

		assert.Len(t, *dialogs, 2)
	})
}
