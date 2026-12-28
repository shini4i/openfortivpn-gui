package ui

import "strings"

// vpnErrorDialog is an open dialog whose text can still change.
type vpnErrorDialog interface{ SetBody(body string) }

// vpnErrorReport collects the errors of one connection attempt. openfortivpn
// prints a single failure as several ERROR lines, so they share one dialog.
type vpnErrorReport struct {
	// lines holds every line reported so far, repeats excluded.
	lines []string
	// firstShown is the index in lines where the open dialog's text starts.
	firstShown int
	// repeated counts how many lines of a repeated block have been matched.
	repeated int
	// dialog is nil once the user has dismissed it.
	dialog vpnErrorDialog
}

// add records message and reports whether it is new. openfortivpn repeats a
// connection failure when it fails to log out. A repeat is the same line twice in
// a row, or the block again in order: one block may contain equal lines.
func (r *vpnErrorReport) add(message string) bool {
	if r.repeated < len(r.lines) && r.lines[r.repeated] == message {
		r.repeated++
		return false
	}
	if n := len(r.lines); n > 0 && r.lines[n-1] == message {
		return false
	}
	r.repeated = 0
	r.lines = append(r.lines, message)
	return true
}

// reportVPNError shows message in the current attempt's error dialog, opening
// one if none is showing. Must run on the GTK main thread.
func (w *MainWindow) reportVPNError(message string) {
	if w.vpnErrors == nil {
		w.vpnErrors = &vpnErrorReport{}
	}
	report := w.vpnErrors

	if !report.add(message) {
		return
	}
	if report.dialog != nil {
		report.dialog.SetBody(strings.Join(report.lines[report.firstShown:], "\n"))
		return
	}

	report.firstShown = len(report.lines) - 1
	report.dialog = w.presentVPNError(message, func() { report.dialog = nil })
}

// showVPNErrorDialog is the default presentVPNError.
func (w *MainWindow) showVPNErrorDialog(message string, onDismissed func()) vpnErrorDialog {
	dialog := w.openErrorDialog("VPN Error", message)
	dialog.ConnectResponse(func(string) { onDismissed() })
	return dialog
}
