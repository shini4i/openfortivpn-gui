package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

type fakePrompt struct{ closed bool }

func (p *fakePrompt) Close() { p.closed = true }

// otpWindow returns a window whose prompts are recorded instead of shown.
func otpWindow() (w *MainWindow, c *fakeController, shown *[]*fakePrompt, answer *func(OTPDialogResult)) {
	c = &fakeController{state: vpn.StateConnecting}
	shown = &[]*fakePrompt{}
	answer = new(func(OTPDialogResult))
	w = &MainWindow{
		deps:         &MainWindowDeps{VPNController: c},
		presentError: func(string, string) {},
	}
	runInline(w)
	w.presentOTP = func(onResult func(OTPDialogResult)) otpPrompt {
		*answer = onResult
		p := &fakePrompt{}
		*shown = append(*shown, p)
		return p
	}
	return w, c, shown, answer
}

func TestPromptOTP(t *testing.T) {
	p := &profile.Profile{ID: "p", AuthMethod: profile.AuthMethodPassword}

	t.Run("sends the token once", func(t *testing.T) {
		w, c, shown, answer := otpWindow()
		w.trackAttempt(p)
		w.promptOTP()
		w.promptOTP()
		(*answer)(OTPDialogResult{OTP: "123456"})

		assert.Len(t, *shown, 1)
		assert.Equal(t, []string{"123456"}, c.otps)
		assert.True(t, w.otpRequested)
	})

	t.Run("no attempt, no prompt", func(t *testing.T) {
		w, _, shown, _ := otpWindow()
		w.promptOTP()
		assert.Empty(t, *shown)
	})

	t.Run("cancel disconnects", func(t *testing.T) {
		w, c, _, answer := otpWindow()
		w.trackAttempt(p)
		w.promptOTP()
		(*answer)(OTPDialogResult{Cancelled: true})

		assert.Empty(t, c.otps)
		assert.Equal(t, 1, c.disconnects)
	})

	t.Run("rejected submission shows the error and disconnects", func(t *testing.T) {
		w, c, _, answer := otpWindow()
		var shownErrors []string
		w.presentError = func(_, message string) { shownErrors = append(shownErrors, message) }
		c.otpErr = errors.New("gone")
		w.trackAttempt(p)
		w.promptOTP()
		(*answer)(OTPDialogResult{OTP: "123456"})

		assert.Equal(t, []string{"gone"}, shownErrors)
		assert.Equal(t, 1, c.disconnects)
	})

	t.Run("late answer from a replaced prompt is ignored", func(t *testing.T) {
		w, c, shown, answer := otpWindow()
		w.trackAttempt(p)
		w.promptOTP()
		stale := *answer
		w.trackAttempt(p)
		w.promptOTP()
		stale(OTPDialogResult{OTP: "123456"})
		stale(OTPDialogResult{Cancelled: true})

		assert.Empty(t, c.otps)
		assert.Zero(t, c.disconnects)
		assert.Len(t, *shown, 2)
		assert.NotNil(t, w.otpDialog, "the current prompt stays open")
		assert.False(t, (*shown)[1].closed)
	})

	t.Run("prompt event from the controller opens the dialog", func(t *testing.T) {
		w, _, shown, _ := otpWindow()
		w.scheduleOnMain = func(fn func()) { fn() }
		w.trackAttempt(p)

		w.handleEvent(&vpn.OutputEvent{Type: vpn.EventOTPRequired})

		assert.Len(t, *shown, 1)
	})

	t.Run("new attempt closes the prompt and forgets the request", func(t *testing.T) {
		w, c, shown, answer := otpWindow()
		w.trackAttempt(p)
		w.promptOTP()
		stale := *answer
		w.trackAttempt(p)
		stale(OTPDialogResult{OTP: "123456"})

		assert.True(t, (*shown)[0].closed)
		assert.False(t, w.otpRequested)
		assert.Empty(t, c.otps)
	})

	t.Run("finished attempt closes the prompt", func(t *testing.T) {
		w, _, shown, _ := otpWindow()
		w.trackAttempt(p)
		w.promptOTP()
		w.releaseConnectingProfile(vpn.StateFailed)

		assert.True(t, (*shown)[0].closed)
	})
}
