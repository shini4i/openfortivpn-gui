package ui

import (
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

// StatusDisplay shows the current VPN connection status in a compact form.
type StatusDisplay struct {
	widget *gtk.Box

	// Status components
	icon             *gtk.Image
	stateLabel       *gtk.Label
	profileSeparator *gtk.Separator
	profileLabel     *gtk.Label
	ipSeparator      *gtk.Separator
	ipLabel          *gtk.Label

	// State
	state       vpn.ConnectionState
	profileName string
	assignedIP  string
}

// NewStatusDisplay creates a new status display widget.
func NewStatusDisplay() *StatusDisplay {
	sd := &StatusDisplay{
		state: vpn.StateDisconnected,
	}

	sd.setupWidget()
	return sd
}

// setupWidget creates the compact status display UI.
// Layout when connected: shield  Connected  │  Office  │  10.0.0.2
func (sd *StatusDisplay) setupWidget() {
	sd.widget = gtk.NewBox(gtk.OrientationHorizontal, 12)
	sd.widget.SetHAlign(gtk.AlignCenter)
	sd.widget.SetMarginTop(8)
	sd.widget.SetMarginBottom(8)

	// Shield, shown only while a tunnel is up
	sd.icon = gtk.NewImageFromIconName("network-vpn-symbolic")
	sd.icon.AddCSSClass("success")
	sd.widget.Append(sd.icon)

	// State label
	sd.stateLabel = gtk.NewLabel("Disconnected")
	sd.stateLabel.AddCSSClass("heading")
	sd.widget.Append(sd.stateLabel)

	// Name of the profile the connection belongs to
	sd.profileSeparator = gtk.NewSeparator(gtk.OrientationVertical)
	sd.widget.Append(sd.profileSeparator)
	sd.profileLabel = gtk.NewLabel("")
	sd.profileLabel.SetEllipsize(pango.EllipsizeEnd)
	sd.widget.Append(sd.profileLabel)

	// Tunnel address
	sd.ipSeparator = gtk.NewSeparator(gtk.OrientationVertical)
	sd.widget.Append(sd.ipSeparator)
	sd.ipLabel = gtk.NewLabel("")
	sd.ipLabel.AddCSSClass("numeric")
	sd.ipLabel.SetOpacity(dimmedOpacity) // Subtle dimming without being invisible in dark themes
	sd.widget.Append(sd.ipLabel)

	sd.updateStateDisplay()
}

// SetState updates the displayed connection state.
func (sd *StatusDisplay) SetState(state vpn.ConnectionState) {
	glib.IdleAdd(func() {
		sd.state = state
		sd.updateStateDisplay()
	})
}

// assignedIPVisible reports whether the tunnel address should be shown. The
// address describes a live tunnel, so every other state hides it rather than
// leaving the previous connection's address on screen.
func assignedIPVisible(state vpn.ConnectionState, assignedIP string) bool {
	return state == vpn.StateConnected && assignedIP != ""
}

// profileNameVisible reports whether the status should name a profile. The name
// says whose connection the state describes, so it is hidden when there is no
// connection to describe or its profile is unknown.
func profileNameVisible(state vpn.ConnectionState, name string) bool {
	return state != vpn.StateDisconnected && name != ""
}

// updateStateDisplay updates the UI based on the current state.
func (sd *StatusDisplay) updateStateDisplay() {
	var stateText string

	switch sd.state {
	case vpn.StateDisconnected:
		stateText = "Disconnected"
	case vpn.StateConnecting:
		stateText = "Connecting…"
	case vpn.StateAuthenticating:
		stateText = "Authenticating…"
	case vpn.StateConnected:
		stateText = "Connected"
	case vpn.StateReconnecting:
		stateText = "Reconnecting…"
	case vpn.StateFailed:
		stateText = "Failed"
	default:
		stateText = string(sd.state)
	}

	sd.icon.SetVisible(sd.state == vpn.StateConnected)

	showProfile := profileNameVisible(sd.state, sd.profileName)
	sd.profileLabel.SetText(sd.profileName)
	sd.profileLabel.SetVisible(showProfile)
	sd.profileSeparator.SetVisible(showProfile)

	showIP := assignedIPVisible(sd.state, sd.assignedIP)
	sd.ipLabel.SetText(sd.assignedIP)
	sd.ipLabel.SetVisible(showIP)
	sd.ipSeparator.SetVisible(showIP)

	sd.stateLabel.SetLabel(stateText)

	// Update state label CSS
	sd.stateLabel.RemoveCSSClass("success")
	sd.stateLabel.RemoveCSSClass("error")
	sd.stateLabel.RemoveCSSClass("warning")

	switch sd.state {
	case vpn.StateConnected:
		sd.stateLabel.AddCSSClass("success")
	case vpn.StateFailed:
		sd.stateLabel.AddCSSClass("error")
	case vpn.StateConnecting, vpn.StateAuthenticating, vpn.StateReconnecting:
		sd.stateLabel.AddCSSClass("warning")
	}
}

// SetProfileName sets the name of the profile whose connection the status
// describes. Must be called on the GTK main thread.
func (sd *StatusDisplay) SetProfileName(name string) {
	sd.profileName = name
	glib.IdleAdd(sd.updateStateDisplay)
}

// SetAssignedIP sets the assigned IP address to display.
func (sd *StatusDisplay) SetAssignedIP(ip string) {
	glib.IdleAdd(func() {
		sd.assignedIP = ip
		sd.updateStateDisplay()
	})
}

// Widget returns the root GTK widget for the status display.
func (sd *StatusDisplay) Widget() gtk.Widgetter {
	return sd.widget
}
