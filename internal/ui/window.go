package ui

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/shini4i/openfortivpn-gui/internal/config"
	"github.com/shini4i/openfortivpn-gui/internal/keyring"
	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/shini4i/openfortivpn-gui/internal/reconnect"
	"github.com/shini4i/openfortivpn-gui/internal/stats"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

const (
	windowDefaultWidth  = 900
	windowDefaultHeight = 600

	// focusClearDelayMs is the delay in milliseconds before clearing focus/selection
	// after window presentation. GTK's internal focus handling needs time to complete;
	// 50ms was empirically determined to be sufficient.
	focusClearDelayMs = 50
)

// MainWindowDeps holds the dependencies required by MainWindow.
type MainWindowDeps struct {
	ProfileStore     profile.StoreInterface
	KeyringStore     keyring.Store
	VPNController    vpn.VPNController
	ConfigManager    *config.Manager
	Tray             *TrayIcon
	Notifier         *Notifier
	StatsCollector   *stats.Collector
	ReconnectManager *reconnect.Manager
	// InitialProfileID names the profile of a tunnel the helper daemon already
	// had up when the application started. Empty when there was none.
	InitialProfileID string
	// InitialConnectedSince is when that tunnel came up. Zero when it is unknown.
	InitialConnectedSince time.Time
	// Ctx is the application-level context for VPN operations.
	// When cancelled, ongoing VPN connections should be terminated.
	Ctx context.Context
}

// MainWindow represents the main application window with split view layout.
type MainWindow struct {
	window *adw.ApplicationWindow
	deps   *MainWindowDeps

	// UI components
	toastOverlay  *adw.ToastOverlay
	splitView     *adw.NavigationSplitView
	contentPage   *adw.NavigationPage
	profileList   *ProfileList
	profileEditor *ProfileEditor
	statusDisplay *StatusDisplay
	statsDisplay  *StatsDisplay
	connectButton *gtk.Button
	logDialog     *LogDialog
	// unreadableProfiles tells the user about profile files missing from the list.
	unreadableProfiles *unreadableProfilesBanner

	// State
	selectedProfile *profile.Profile

	// connectingProfile is the profile whose connection is in flight or up. It
	// identifies whose stored password to discard when the gateway rejects the
	// credentials, since error events carry no profile of their own, and which
	// profile the tray, notifications, status display and sidebar report.
	connectingProfile *profile.Profile
	// otpDialog is the open 2FA prompt, nil when none is showing.
	otpDialog otpPrompt
	// otpSeq tells the open prompt from earlier ones.
	otpSeq int
	// presentOTP opens the prompt. It is a field so tests can run without GTK.
	presentOTP func(onResult func(OTPDialogResult)) otpPrompt
	// otpRequested records that the current attempt asked for a token, so a
	// rejection cannot be blamed on the saved password.
	otpRequested bool

	// connection counts the connections started from this window. Callbacks
	// arrive on a background goroutine and run later on the main thread, so
	// they carry the count they were raised under and are dropped if a newer
	// connection has begun in between.
	connection connectionCounter

	// vpnErrors is the report of the current attempt's errors, nil until the
	// first one.
	vpnErrors *vpnErrorReport

	// Callbacks
	onProfileConnecting func(profileID string)

	// scheduleOnMain marshals a function onto the GTK main thread. It defaults
	// to glib.IdleAdd and is injectable so tests can run handlers synchronously
	// without a running GTK main loop.
	scheduleOnMain func(func())

	// runInBackground runs a call that may block off the GTK main thread. It
	// defaults to a new goroutine and is injectable like scheduleOnMain.
	runInBackground func(func())

	// disconnecting is set while a disconnect is in progress, so that a second
	// request does not start another one. Used only on the GTK main thread.
	disconnecting bool

	// presentError shows an error dialog. It defaults to showErrorDialog and is
	// injectable so tests can drive handlers that report failures without
	// constructing GTK widgets.
	presentError func(title, message string)

	// presentVPNError opens the dialog that collects one attempt's errors. It
	// defaults to showVPNErrorDialog and is injectable like presentError.
	presentVPNError func(message string, onDismissed func()) vpnErrorDialog

	// presentToast shows a transient confirmation. It defaults to showToast and
	// is injectable for the same reason as presentError.
	presentToast func(message string)

	// showSavedProfile brings the profile list in line with a just-saved
	// profile. It defaults to refreshProfileList and is injectable for the same
	// reason as presentError.
	showSavedProfile func(p *profile.Profile, isNew bool)
}

// NewMainWindow creates a new main window instance.
func NewMainWindow(app *adw.Application, deps *MainWindowDeps) *MainWindow {
	w := &MainWindow{
		deps:            deps,
		scheduleOnMain:  func(fn func()) { glib.IdleAdd(fn) },
		runInBackground: func(fn func()) { go fn() },
	}
	w.presentError = w.showErrorDialog
	w.presentVPNError = w.showVPNErrorDialog
	w.presentOTP = w.showOTPPrompt
	w.presentToast = w.showToast
	w.showSavedProfile = w.refreshProfileList

	w.setupWindow(app)
	w.setupLayout()
	w.setupCallbacks()
	w.loadProfiles()
	w.showInitialState()

	return w
}

// setupWindow creates and configures the application window.
func (w *MainWindow) setupWindow(app *adw.Application) {
	w.window = adw.NewApplicationWindow(&app.Application)
	w.window.SetTitle("OpenFortiVPN")
	w.window.SetDefaultSize(windowDefaultWidth, windowDefaultHeight)

	// Handle window close: hide instead of quit, so the app stays in the tray.
	// With no tray the window closes normally, and the app quits with it.
	w.window.ConnectCloseRequest(func() bool {
		if w.deps.Tray == nil {
			return false
		}
		// Use IdleAdd to ensure hide happens on GTK main thread
		glib.IdleAdd(func() {
			w.window.SetVisible(false)
		})
		return true // Prevent default close behavior
	})
}

// setupLayout creates the split view layout with sidebar and content.
func (w *MainWindow) setupLayout() {
	// Create the split view
	w.splitView = adw.NewNavigationSplitView()

	// Create sidebar (profile list)
	w.profileList = NewProfileList()
	sidebarPage := w.createSidebarPage()
	w.splitView.SetSidebar(sidebarPage)

	// Create content area (profile editor + status)
	w.profileEditor = NewProfileEditor()
	w.statusDisplay = NewStatusDisplay()
	w.statsDisplay = NewStatsDisplay()
	w.contentPage = w.createContentPage()
	w.splitView.SetContent(w.contentPage)

	// Set up adaptive behavior
	w.splitView.SetMinSidebarWidth(250)
	w.splitView.SetMaxSidebarWidth(400)

	// Add breakpoint for mobile/narrow view
	breakpoint := adw.NewBreakpoint(adw.BreakpointConditionParse("max-width: 600sp"))
	breakpoint.AddSetter(w.splitView, "collapsed", true)
	w.window.AddBreakpoint(breakpoint)

	// Toast overlay wraps the whole content so transient confirmations are
	// visible from either pane of the split view.
	w.toastOverlay = adw.NewToastOverlay()
	w.toastOverlay.SetChild(w.splitView)

	w.window.SetContent(w.toastOverlay)
}

// createSidebarPage creates the navigation page for the sidebar.
func (w *MainWindow) createSidebarPage() *adw.NavigationPage {
	// Header bar with add button
	headerBar := adw.NewHeaderBar()

	addButton := gtk.NewButtonFromIconName("list-add-symbolic")
	addButton.SetTooltipText("Add Profile")
	addButton.ConnectClicked(func() {
		w.onAddProfile()
		w.showContentPage()
	})
	headerBar.PackStart(addButton)

	// Menu button
	menuButton := gtk.NewMenuButton()
	menuButton.SetIconName("open-menu-symbolic")
	menuButton.SetMenuModel(w.createMainMenu())
	headerBar.PackEnd(menuButton)

	// Toolbar view for sidebar
	toolbarView := adw.NewToolbarView()
	toolbarView.AddTopBar(headerBar)
	w.unreadableProfiles = newUnreadableProfilesBanner(w)
	toolbarView.AddTopBar(w.unreadableProfiles.banner)
	toolbarView.SetContent(w.profileList.Widget())

	// Create navigation page
	page := adw.NewNavigationPage(toolbarView, "Profiles")
	page.SetTag("sidebar")

	return page
}

// createContentPage creates the navigation page for the main content area.
func (w *MainWindow) createContentPage() *adw.NavigationPage {
	// Create log dialog
	w.logDialog = NewLogDialog()

	// Header bar
	headerBar := adw.NewHeaderBar()

	// View Log button
	logButton := gtk.NewButtonFromIconName("utilities-terminal-symbolic")
	logButton.SetTooltipText("View Connection Log")
	logButton.ConnectClicked(func() {
		w.logDialog.Present(w.window)
	})
	headerBar.PackStart(logButton)

	// Connect/Disconnect button
	w.connectButton = gtk.NewButtonWithLabel("Connect")
	w.connectButton.AddCSSClass("suggested-action")
	w.connectButton.ConnectClicked(w.onConnectClicked)
	headerBar.PackEnd(w.connectButton)

	// Main content box
	contentBox := gtk.NewBox(gtk.OrientationVertical, 0)

	// Add compact status display at top
	contentBox.Append(w.statusDisplay.Widget())

	// Add stats display (hidden by default, shown when connected)
	contentBox.Append(w.statsDisplay.Widget())

	// Separator
	sep := gtk.NewSeparator(gtk.OrientationHorizontal)
	contentBox.Append(sep)

	// Add profile editor (scrollable, takes available space)
	scrolledWindow := gtk.NewScrolledWindow()
	scrolledWindow.SetVExpand(true)
	scrolledWindow.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scrolledWindow.SetChild(w.profileEditor.Widget())
	contentBox.Append(scrolledWindow)

	// Toolbar view
	toolbarView := adw.NewToolbarView()
	toolbarView.AddTopBar(headerBar)
	toolbarView.SetContent(contentBox)

	// Create navigation page
	page := adw.NewNavigationPage(toolbarView, contentTitle(nil))
	page.SetTag("content")

	return page
}

// createMainMenu creates the application menu model.
func (w *MainWindow) createMainMenu() *gio.Menu {
	menu := gio.NewMenu()

	// Add menu items
	menu.Append("Preferences", "app.preferences")
	menu.Append("About", "app.about")
	menu.Append("Quit", "app.quit")

	return menu
}

// setupCallbacks registers callbacks for VPN controller events.
func (w *MainWindow) setupCallbacks() {
	// Profile selection callback
	w.profileList.OnProfileSelected(w.openProfile)
	w.profileList.OnProfileActivated(w.showContentPage)

	// Profile save callback - save changes when user clicks Save
	w.profileEditor.OnSave(func(p *profile.Profile) error {
		err := w.persistProfile(p)
		if err != nil {
			w.showError("Error Saving Profile", err.Error())
		}
		return err
	})

	// Profile deletion callback
	w.profileList.OnProfileDeleted(func(p *profile.Profile) {
		w.onDeleteProfile(p)
	})

	// Saved password removal callback
	w.profileEditor.OnForgetPassword(w.onForgetPassword)

	// VPN state change callback
	w.deps.VPNController.OnStateChange(w.handleStateChange)

	// VPN output callback - send logs to dialog.
	// AppendLog self-marshals via glib.IdleAdd, so no extra marshaling is
	// needed here even though this fires on the controller's background
	// goroutine.
	w.deps.VPNController.OnOutput(func(line string) {
		w.logDialog.AppendLog(line)
	})

	// VPN error callback
	w.deps.VPNController.OnError(w.handleError)

	// VPN event callback for IP assignment and SAML authentication
	w.deps.VPNController.OnEvent(w.handleEvent)
}

// handleStateChange responds to VPN connection state transitions.
//
// State changes are delivered on the controller's output-processing goroutine,
// not the GTK main thread. GTK and the systray/D-Bus stack are not
// thread-safe, so touching them from a background goroutine corrupts their
// state and crashes the process with a SIGSEGV. All work is therefore marshaled
// onto the main thread via scheduleOnMain.
func (w *MainWindow) handleStateChange(oldState, newState vpn.ConnectionState) {
	w.countConnection(newState)

	connection := w.connection.current()
	w.scheduleOnMain(func() {
		if !w.connection.isCurrent(connection) {
			slog.Debug("Dropping state change from a superseded connection",
				"from", oldState, "to", newState)
			return
		}

		// Read before the release below, which forgets the profile once the
		// connection ends — the notification for that end still names it.
		profileName := w.activeProfileName()
		w.releaseConnectingProfile(newState)

		// Reset reconnect state on successful connection
		if newState == vpn.StateConnected && w.deps.ReconnectManager != nil {
			w.deps.ReconnectManager.OnConnectionSucceeded()
			// The user has already asked for this tunnel to be stopped.
			if w.disconnecting {
				w.deps.ReconnectManager.SetUserDisconnect()
			}
		}

		// Determine display state (may override to Reconnecting)
		displayState := newState
		if w.deps.ReconnectManager != nil && w.deps.ReconnectManager.ShouldReconnect(oldState, newState) {
			w.deps.ReconnectManager.StartReconnect()
			displayState = vpn.StateReconnecting
		}

		// Update status display
		w.statusDisplay.SetState(displayState)

		// Update connect button state
		w.updateConnectButton(displayState)

		// Mark the connected profile in the sidebar
		if w.profileList != nil {
			w.profileList.SetConnected(w.connectedProfileID(displayState))
		}

		// Update tray. Read after the release: once the connection ends, the
		// tray's Connect item names the profile Connect would now use.
		if w.deps.Tray != nil {
			w.deps.Tray.SetState(displayState)
			if trayName := w.activeProfileName(); trayName != "" {
				w.deps.Tray.SetProfileName(trayName)
			}
		}

		// Send notifications
		if w.deps.Notifier != nil {
			if profileName == "" {
				profileName = "VPN"
			}
			switch displayState {
			case vpn.StateConnected:
				w.deps.Notifier.NotifyConnected(profileName)
			case vpn.StateDisconnected:
				w.deps.Notifier.NotifyDisconnected(profileName)
			case vpn.StateFailed:
				w.deps.Notifier.NotifyConnectionFailed(profileName)
			case vpn.StateReconnecting:
				w.deps.Notifier.NotifyReconnecting(profileName)
			}
		}

		// Manage stats collector and display based on actual connection state (not displayState)
		// to ensure proper cleanup during reconnects and avoid carrying stale baseline data
		switch newState {
		case vpn.StateConnected:
			w.showStats(time.Time{})
		case vpn.StateDisconnected, vpn.StateFailed:
			w.statsDisplay.SetVisible(false)
			w.stopStatsCollector()
		}
	})
}

// handleError reports a VPN error to the user.
//
// Errors are emitted on the controller's output-processing goroutine.
// presentVPNError constructs and presents a GTK dialog, which is not thread-safe,
// so the work is marshaled onto the main thread via scheduleOnMain.
func (w *MainWindow) handleError(err error) {
	connection := w.connection.current()
	w.scheduleOnMain(func() {
		if !w.connection.isCurrent(connection) {
			slog.Debug("Dropping error from a superseded connection", "error", err)
			return
		}
		w.discardRejectedPassword(err)
		w.reportVPNError(err.Error())
	})
}

// countConnection records a newly announced connection. Counting it here rather
// than at the connect call is deliberate: the controller announces Connecting
// while it holds off the previous attempt's callbacks, so a callback still in
// flight cannot read this connection's count and pass for it later.
func (w *MainWindow) countConnection(newState vpn.ConnectionState) {
	if newState == vpn.StateConnecting {
		w.connection.begin()
	}
}

// activeProfileName names the profile the tray and notifications should report:
// the one connecting or connected, else the sidebar selection (also used for an
// existing tunnel whose profile could not be loaded). Empty when there is neither.
func (w *MainWindow) activeProfileName() string {
	if w.connectingProfile != nil {
		return w.connectingProfile.Name
	}
	if w.selectedProfile != nil {
		return w.selectedProfile.Name
	}
	return ""
}

// connectedProfileID returns the ID of the profile whose tunnel is up in the
// given state. Empty when no tunnel is up, or when its profile is unknown.
func (w *MainWindow) connectedProfileID(state vpn.ConnectionState) string {
	if state != vpn.StateConnected || w.connectingProfile == nil {
		return ""
	}
	return w.connectingProfile.ID
}

// releaseConnectingProfile forgets the in-flight profile once its attempt has
// finished, so a late credential error cannot discard the stored password of
// whichever profile is connecting by then. The controller emits a failure's
// error before the terminal state, so the discard still gets its chance.
func (w *MainWindow) releaseConnectingProfile(newState vpn.ConnectionState) {
	if newState == vpn.StateDisconnected || newState == vpn.StateFailed {
		w.connectingProfile = nil
		w.closeOTPDialog()
	}
}

// discardRejectedPassword deletes the in-flight profile's stored password when
// the gateway rejected it. Without this a mistyped password stays cached and
// every later connect silently reuses it, since connect() only prompts when the
// keyring lookup comes back empty — leaving no way to correct it from the UI.
func (w *MainWindow) discardRejectedPassword(err error) {
	if err == nil || w.connectingProfile == nil || w.deps.KeyringStore == nil {
		return
	}
	if !vpn.IsCredentialFailure(err.Error()) {
		return
	}

	// Only when the password is the sole credential. A rejected one-time
	// password yields the same gateway error, so acting on it for OTP profiles
	// would delete the still-valid account password on every expired token.
	if w.otpRequested || w.connectingProfile.AuthMethod != profile.AuthMethodPassword {
		return
	}

	profileID := w.connectingProfile.ID
	if delErr := w.deps.KeyringStore.Delete(profileID); delErr != nil {
		slog.Warn("Failed to discard rejected password",
			"profile_id", profileID, "error", delErr)
		return
	}

	slog.Info("Discarded rejected password; the next connection will prompt again",
		"profile_id", profileID)
}

// persistProfile saves p, shows it in the list and selects it. Every save of the
// editor form goes through here. A pending reconnect of p uses the saved values,
// or is abandoned if p can no longer reconnect on its own. On error, neither the
// list nor selectedProfile changes.
func (w *MainWindow) persistProfile(p *profile.Profile) error {
	isNew, err := w.saveProfile(p)
	if err != nil {
		return err
	}
	w.showSavedProfile(p, isNew)
	w.selectedProfile = p
	w.showContentTitle(p)
	if w.connectingProfile != nil && w.connectingProfile.ID == p.ID {
		w.showStatusProfile(p.Name)
	}
	canReconnect := p.AutoReconnect && p.AuthMethod != profile.AuthMethodOTP
	if rm := w.deps.ReconnectManager; rm != nil && rm.UpdateProfile(p) && !canReconnect {
		w.abandonReconnect()
	}
	return nil
}

// showContentPage brings the editor page forward in a narrow window, where only
// one of the two pages is visible. In a wide window it changes nothing on screen.
func (w *MainWindow) showContentPage() {
	w.splitView.SetShowContent(true)
}

// openProfile shows the profile selected in the list. GTK also reports the
// selected row again, for example when it regains focus after another row is
// removed. The editor then keeps its unsaved changes.
func (w *MainWindow) openProfile(p *profile.Profile) {
	reselected := w.selectedProfile != nil && w.selectedProfile.ID == p.ID
	w.selectedProfile = p
	if !reselected {
		w.profileEditor.SetProfile(p)
	}
	w.showContentTitle(p)
	// Update tray to show which profile will be connected. While a
	// connection is in flight the tray names that profile instead.
	if w.deps.Tray != nil && w.connectingProfile == nil {
		w.deps.Tray.SetProfileName(p.Name)
	}
}

// refreshProfileList is the default showSavedProfile. A new profile reloads
// the list and selects it; a tracked one only has its row updated.
func (w *MainWindow) refreshProfileList(p *profile.Profile, isNew bool) {
	if isNew {
		w.loadProfiles()
		w.profileList.SelectProfile(p.ID)
		return
	}
	w.profileList.UpdateProfile(p)
}

// saveProfile persists p and then drops a stored password the profile no
// longer authenticates with. It reports whether p is new, meaning the profile
// list does not track it yet.
func (w *MainWindow) saveProfile(p *profile.Profile) (isNew bool, err error) {
	// Read before the store write, while the list still holds the saved state.
	previous := w.profileList.GetProfileByID(p.ID)

	if err := w.deps.ProfileStore.Save(p); err != nil {
		return false, err
	}

	w.discardPasswordForAuthMethod(previous, p)

	return previous == nil, nil
}

// discardPasswordForAuthMethod deletes a profile's stored password once the
// profile no longer authenticates with one: the entry is keyed by profile ID,
// so it would stay unreachable from the UI (the Forget button is hidden for
// certificate and SAML profiles) yet be reused if password auth returns.
func (w *MainWindow) discardPasswordForAuthMethod(prev, p *profile.Profile) {
	if p == nil || w.deps.KeyringStore == nil || p.AuthMethod.NeedsPassword() {
		return
	}

	// Only a profile that used to need a password can have one stored, and a
	// delete unlocks the login keyring, so never probe for the rest.
	if prev == nil || !prev.AuthMethod.NeedsPassword() {
		return
	}

	if err := w.deps.KeyringStore.Delete(p.ID); err != nil {
		slog.Warn("Failed to discard password after auth method change",
			"profile_id", p.ID, "error", err)
		w.showError("Error Removing Saved Password", err.Error())
		return
	}

	slog.Info("Discarded saved password; the profile no longer uses one",
		"profile_id", p.ID, "auth_method", p.AuthMethod)
}

// handleEvent reacts to parsed VPN output events (IP assignment, SAML auth).
//
// Events are emitted on the controller's output-processing goroutine and may
// touch GTK (e.g. opening a browser or showing an error dialog for SAML
// authentication), so the work is marshaled onto the main thread.
func (w *MainWindow) handleEvent(event *vpn.OutputEvent) {
	connection := w.connection.current()
	w.scheduleOnMain(func() {
		if !w.connection.isCurrent(connection) {
			slog.Debug("Dropping event from a superseded connection", "event", event.Type)
			return
		}
		switch event.Type {
		case vpn.EventGotIP:
			if ip := event.GetData("ip"); ip != "" {
				w.statusDisplay.SetAssignedIP(ip)
			}
		case vpn.EventOTPRequired:
			w.promptOTP()
		case vpn.EventAuthenticate:
			// Open browser for SAML/web authentication
			if url := event.GetData("url"); url != "" {
				w.openBrowser(url)
			}
		}
	})
}

// loadProfiles loads all profiles from the store and populates the list.
func (w *MainWindow) loadProfiles() {
	result, err := w.deps.ProfileStore.List()
	if err != nil {
		w.showError("Error Loading Profiles", err.Error())
		return
	}

	w.unreadableProfiles.show(result.Errors)

	w.profileList.SetProfiles(result.Profiles)

	if len(result.Profiles) == 0 {
		// No profiles - auto-create a new one for first-time users
		w.onAddProfile()
		return
	}

	// Try to select the last used profile (DefaultProfileID from config)
	profileIDToSelect := w.getDefaultProfileID(result.Profiles)
	w.profileList.SelectProfile(profileIDToSelect)

	w.clearFocusAndSelection()
}

// getDefaultProfileID returns the profile ID to select on startup.
// Uses DefaultProfileID from config if it exists in the profiles list,
// otherwise falls back to the first profile.
// Precondition: profiles slice must not be empty.
func (w *MainWindow) getDefaultProfileID(profiles []*profile.Profile) string {
	if len(profiles) == 0 {
		slog.Error("getDefaultProfileID called with empty profiles slice")
		return ""
	}

	if w.deps.ConfigManager == nil {
		return profiles[0].ID
	}

	cfg := w.deps.ConfigManager.GetConfig()
	if cfg.DefaultProfileID != "" {
		// Verify the default profile still exists
		for _, p := range profiles {
			if p.ID == cfg.DefaultProfileID {
				return cfg.DefaultProfileID
			}
		}
		slog.Debug("Default profile not found, selecting first profile",
			"default_profile_id", cfg.DefaultProfileID)
	}

	return profiles[0].ID
}

// onAddProfile handles the add profile button click.
func (w *MainWindow) onAddProfile() {
	// Create new profile with defaults but don't save yet
	newProfile := profile.NewProfile("")

	// Clear selection in list and set profile in editor for editing
	w.profileList.ClearSelection()
	w.selectedProfile = newProfile
	w.profileEditor.SetProfile(newProfile)
	w.profileEditor.MarkNewProfile()
	w.showContentTitle(newProfile)
}

// onDeleteProfile handles profile deletion.
func (w *MainWindow) onDeleteProfile(p *profile.Profile) {
	w.confirmDestructive(
		"Delete Profile?",
		"\""+p.Name+"\" and its saved password will be deleted. This cannot be undone.",
		"delete", "Delete",
		func() { w.performDeleteProfile(p) },
	)
}

// confirmDestructive presents a cancel-by-default confirmation dialog and runs
// onConfirm only when the user picks the destructive response.
func (w *MainWindow) confirmDestructive(heading, body, responseID, responseLabel string, onConfirm func()) {
	dialog := adw.NewAlertDialog(heading, "")
	dialog.SetBody(body)
	dialog.AddResponse("cancel", "Cancel")
	dialog.AddResponse(responseID, responseLabel)
	dialog.SetResponseAppearance(responseID, adw.ResponseDestructive)
	dialog.SetDefaultResponse("cancel")
	dialog.SetCloseResponse("cancel")

	dialog.ConnectResponse(func(response string) {
		if response == responseID {
			onConfirm()
		}
	})

	dialog.Present(w.window)
}

// performDeleteProfile deletes the profile after confirmation, then its saved
// password. Another profile open in the editor keeps its unsaved changes.
func (w *MainWindow) performDeleteProfile(p *profile.Profile) {
	if err := w.deps.ProfileStore.Delete(p.ID); err != nil && !errors.Is(err, profile.ErrStoreNotFound) {
		w.showError("Error Deleting Profile", err.Error())
		return
	}

	if err := w.deps.KeyringStore.Delete(p.ID); err != nil {
		slog.Warn("Failed to delete password from keyring", "error", err, "profile_id", p.ID)
		// Without password authentication there is most likely nothing left behind.
		if p.AuthMethod.NeedsPassword() {
			w.showError("Saved Password Not Removed",
				"The profile was deleted, but its password may still be in the system keyring: "+err.Error())
		}
	}

	if rm := w.deps.ReconnectManager; rm != nil && rm.ForgetProfile(p.ID) {
		w.abandonReconnect()
	}

	if w.selectedProfile == nil || w.selectedProfile.ID != p.ID {
		w.profileList.RemoveProfile(p.ID)
		return
	}

	// The open profile is gone, so clear the editor and select another one.
	w.selectedProfile = nil
	w.profileEditor.SetProfile(nil)
	w.showContentTitle(nil)
	if w.deps.Tray != nil {
		w.deps.Tray.SetProfileName("")
	}
	w.loadProfiles()
}

// onForgetPassword asks for confirmation before dropping a profile's stored
// password.
func (w *MainWindow) onForgetPassword(p *profile.Profile) {
	if p == nil {
		return
	}

	w.confirmDestructive(
		"Forget Saved Password?",
		"The password stored for \""+p.Name+"\" will be removed from the system keyring. "+
			"You will be asked for it the next time you connect.",
		"forget", "Forget",
		func() { w.forgetSavedPassword(p) },
	)
}

// forgetSavedPassword removes the profile's password from the keyring so the
// next connect prompts for it again. It is the only way to replace a stored
// password for an OTP profile, which discardRejectedPassword deliberately
// leaves alone.
func (w *MainWindow) forgetSavedPassword(p *profile.Profile) {
	if p == nil || w.deps.KeyringStore == nil {
		return
	}

	if err := w.deps.KeyringStore.Delete(p.ID); err != nil {
		slog.Warn("Failed to forget saved password", "profile_id", p.ID, "error", err)
		w.showError("Error Forgetting Password", err.Error())
		return
	}

	// Nothing else about the window changes, so this is the only sign the
	// action took effect.
	w.presentToast("Saved password forgotten")

	slog.Info("Forgot saved password; the next connection will prompt again", "profile_id", p.ID)
}

// onConnectClicked handles the connect/disconnect button click. While a
// reconnect is waiting the button reads Disconnect, so it cancels the reconnect.
func (w *MainWindow) onConnectClicked() {
	if w.reconnectWaiting() {
		w.stopReconnect()
		return
	}

	state := w.deps.VPNController.GetState()

	if state.CanDisconnect() {
		w.disconnect()
	} else if state.CanConnect() {
		w.connect()
	}
}

// connect initiates a VPN connection with the selected profile.
func (w *MainWindow) connect() {
	if w.selectedProfile == nil {
		w.showError("No Profile Selected", "Select a profile to connect.")
		return
	}

	// Get the current profile data from editor (in case it was modified)
	currentProfile := w.profileEditor.GetProfile()
	if currentProfile == nil {
		w.showError("Invalid Profile", "Profile data is invalid.")
		return
	}

	// Validate the profile before attempting connection
	if err := currentProfile.Validate(); err != nil {
		w.showError("Validation Error", err.Error())
		return
	}

	// Connecting persists the editor's form values too, auth method included.
	if err := w.persistProfile(currentProfile); err != nil {
		w.showError("Error Saving Profile", err.Error())
		return
	}

	// Notify that we're connecting to this profile (for auto-connect tracking)
	if w.onProfileConnecting != nil {
		w.onProfileConnecting(currentProfile.ID)
	}

	if !currentProfile.AuthMethod.NeedsPassword() {
		w.doConnect(currentProfile, &vpn.ConnectOptions{})
		return
	}

	// Get password from keyring for password-based auth
	password, err := w.deps.KeyringStore.Get(currentProfile.ID)
	if err != nil || !vpn.ValidPassword(password) {
		// Ask again: a malformed stored password would be refused on every attempt.
		w.showPasswordDialog(currentProfile)
		return
	}

	w.doConnect(currentProfile, &vpn.ConnectOptions{Password: password})
}

// ensureWindowVisible presents the main window so that modal dialogs have a
// mapped parent to attach to.
//
// In tray-only mode the window is created lazily but never shown. adw.Dialog
// (and adw.AlertDialog) attaches to its parent window's surface, so presenting
// a dialog on a hidden window displays nothing. Without this, an interactive
// connect from the tray — e.g. a 2FA profile that needs an OTP, or any profile
// without a cached password — would silently do nothing.
func (w *MainWindow) ensureWindowVisible() {
	w.window.SetVisible(true)
	w.window.Present()
}

// showPasswordDialog shows a dialog to enter the password.
func (w *MainWindow) showPasswordDialog(p *profile.Profile) {
	w.ensureWindowVisible()

	dialog := adw.NewAlertDialog("Enter Password", "")
	dialog.SetBody("Enter the password for " + p.Name)

	// Create password entry
	passwordEntry := adw.NewPasswordEntryRow()
	passwordEntry.SetTitle("Password")
	passwordEntry.SetActivatesDefault(true) // Enter activates Connect
	dialog.SetExtraChild(passwordEntry)

	dialog.AddResponse("cancel", "Cancel")
	dialog.AddResponse("connect", "Connect")
	dialog.SetResponseAppearance("connect", adw.ResponseSuggested)
	dialog.SetDefaultResponse("connect")
	dialog.SetCloseResponse("cancel")

	// Connect stays disabled until the password is one the controller accepts.
	// AdwAlertDialog closes on any activated response, so an invalid password
	// cannot be rejected from inside the handler without silently dismissing
	// the dialog. Gating the response also stops Enter from activating it.
	dialog.SetResponseEnabled("connect", false)
	passwordEntry.ConnectChanged(func() {
		dialog.SetResponseEnabled("connect", vpn.ValidPassword(passwordEntry.Text()))
	})

	dialog.ConnectResponse(func(response string) {
		if response != "connect" {
			return
		}

		// Only reachable with a valid password, per the gating above.
		password := passwordEntry.Text()

		// Save password to keyring (log errors but don't block connection)
		if err := w.deps.KeyringStore.Save(p.ID, password); err != nil {
			slog.Warn("Failed to save password to keyring", "error", err, "profile_id", p.ID)
		}

		w.doConnect(p, &vpn.ConnectOptions{Password: password})
	})

	dialog.Present(w.window)
}

// promptOTP asks for the one-time password once the gateway requests it. Only
// then has the password been accepted, which is what makes a gateway send a
// code by email or SMS.
func (w *MainWindow) promptOTP() {
	if w.connectingProfile == nil || w.otpDialog != nil {
		return
	}
	w.otpRequested = true
	w.otpSeq++
	seq := w.otpSeq

	w.otpDialog = w.presentOTP(func(result OTPDialogResult) {
		// A prompt dismissed by closeOTPDialog belongs to a finished attempt.
		if w.otpDialog == nil || seq != w.otpSeq {
			return
		}
		w.otpDialog = nil

		if result.Cancelled {
			w.disconnect()
			return
		}
		if err := w.deps.VPNController.SubmitOTP(result.OTP); err != nil {
			w.showError("Connection Error", err.Error())
			w.disconnect()
		}
	})
}

// otpPrompt is an open one-time password prompt.
type otpPrompt interface{ Close() }

// showOTPPrompt presents the dialog on a visible window.
func (w *MainWindow) showOTPPrompt(onResult func(OTPDialogResult)) otpPrompt {
	w.ensureWindowVisible()

	dialog := NewOTPDialog()
	dialog.OnResult(onResult)
	dialog.Present(w.window)
	return dialog
}

// trackAttempt records whose credentials a new attempt uses, names that profile
// in the status display and forgets what the previous attempt asked for.
// Every path that starts a connection calls it.
func (w *MainWindow) trackAttempt(p *profile.Profile) {
	w.closeOTPDialog()
	w.otpRequested = false
	w.connectingProfile = p
	w.vpnErrors = nil
	w.showStatusProfile(p.Name)
}

// showStatusProfile names the profile whose connection the status display
// describes. Must run on the GTK main thread.
func (w *MainWindow) showStatusProfile(name string) {
	if w.statusDisplay != nil {
		w.statusDisplay.SetProfileName(name)
	}
}

// closeOTPDialog dismisses a prompt whose connection attempt is over.
func (w *MainWindow) closeOTPDialog() {
	if w.otpDialog == nil {
		return
	}
	dialog := w.otpDialog
	w.otpDialog = nil
	dialog.Close()
}

// doConnect performs the actual VPN connection.
func (w *MainWindow) doConnect(p *profile.Profile, opts *vpn.ConnectOptions) {
	// Remember whose credentials are in play so a rejection can invalidate them.
	w.trackAttempt(p)

	// Clear previous logs
	w.logDialog.Clear()

	// Store profile for potential reconnect. Cancel first: a connection the
	// user started begins its own sequence, and must not inherit the attempt
	// count of one that was still retrying.
	if w.deps.ReconnectManager != nil {
		w.deps.ReconnectManager.Cancel()
		w.deps.ReconnectManager.StoreConnectedProfile(p)
	}

	// Use app-level context for VPN connection (cancelled on app shutdown)
	ctx := w.deps.Ctx
	if ctx == nil {
		ctx = context.Background()
	}

	if err := w.deps.VPNController.Connect(ctx, p, opts); err != nil {
		// A refused connect may raise no terminal state to release the profile.
		w.connectingProfile = nil
		w.showStatusProfile("")
		w.showError("Connection Error", err.Error())
	}
}

// disconnect terminates the active VPN connection.
// Sets userInitiatedDisconnect flag to prevent auto-reconnect. It returns at
// once: stopping openfortivpn can take seconds, or as long as the user needs to
// answer an authentication prompt. Must run on the GTK main thread.
func (w *MainWindow) disconnect() {
	if w.disconnecting {
		return
	}
	w.disconnecting = true

	// Mark as user-initiated and cancel any pending reconnect
	if w.deps.ReconnectManager != nil {
		w.deps.ReconnectManager.SetUserDisconnect()
		w.deps.ReconnectManager.Cancel()
	}

	if w.connectButton != nil {
		w.connectButton.SetLabel("Disconnecting…")
		w.connectButton.SetSensitive(false)
	}

	w.runInBackground(func() {
		err := w.deps.VPNController.Disconnect(context.Background())
		w.scheduleOnMain(func() { w.finishDisconnect(err) })
	})
}

// finishDisconnect makes the connect button usable again and reports a failed
// disconnect. Must run on the GTK main thread.
func (w *MainWindow) finishDisconnect(err error) {
	w.disconnecting = false
	w.updateConnectButton(w.deps.VPNController.GetState())

	if err != nil {
		// The tunnel is still up, so its next drop is not the user's doing.
		if w.deps.ReconnectManager != nil {
			w.deps.ReconnectManager.ClearUserDisconnect()
		}
		w.showError("Disconnect Error", err.Error())
	}
}

// contentTitle returns the title of the editor page for profile p, which is nil
// when no profile is selected.
func contentTitle(p *profile.Profile) string {
	switch {
	case p == nil:
		return "No Profile"
	case p.Name == "":
		return "New Profile"
	default:
		return p.Name
	}
}

// showContentTitle titles the editor page after profile p. Must run on the GTK
// main thread.
func (w *MainWindow) showContentTitle(p *profile.Profile) {
	if w.contentPage == nil {
		return
	}
	w.contentPage.SetTitle(contentTitle(p))
}

// updateConnectButton updates the connect button based on VPN state. Must run on
// the GTK main thread, so the button stays in step with the rest of the display.
func (w *MainWindow) updateConnectButton(state vpn.ConnectionState) {
	// finishDisconnect refreshes the button once the disconnect is over.
	if w.connectButton == nil || w.disconnecting {
		return
	}

	switch {
	case state.CanDisconnect():
		// Connected or connecting - show Disconnect
		w.connectButton.SetLabel("Disconnect")
		w.connectButton.RemoveCSSClass("suggested-action")
		w.connectButton.AddCSSClass("destructive-action")
		w.connectButton.SetSensitive(true)
	case state.CanConnect():
		// Disconnected or failed - show Connect
		w.connectButton.SetLabel("Connect")
		w.connectButton.RemoveCSSClass("destructive-action")
		w.connectButton.AddCSSClass("suggested-action")
		w.connectButton.SetSensitive(true)
	default:
		// Unknown state - disable button
		w.connectButton.SetSensitive(false)
	}
}

// showError reports a failure to the user in its own dialog, through the
// presentError seam. Errors from the VPN controller go through reportVPNError.
func (w *MainWindow) showError(title, message string) {
	w.presentError(title, message)
}

// showErrorDialog presents a modal error dialog with a single OK response. The
// window is shown first: in tray-only mode it is hidden, and a dialog on a
// hidden window displays nothing (see ensureWindowVisible).
func (w *MainWindow) showErrorDialog(title, message string) {
	w.openErrorDialog(title, message)
}

// openErrorDialog is showErrorDialog returning the dialog it presented.
func (w *MainWindow) openErrorDialog(title, message string) *adw.AlertDialog {
	w.ensureWindowVisible()
	dialog := adw.NewAlertDialog(title, message)
	dialog.AddResponse("ok", "OK")
	dialog.SetDefaultResponse("ok")
	dialog.Present(w.window)
	return dialog
}

// showToast displays a transient confirmation over the window content.
func (w *MainWindow) showToast(message string) {
	if w.toastOverlay == nil {
		return
	}
	w.toastOverlay.AddToast(adw.NewToast(message))
}

// Present shows the main window.
func (w *MainWindow) Present() {
	w.window.Present()
	w.clearFocusAndSelection()
}

// clearFocusAndSelection clears focus and text selection after a short delay
// to prevent entry field highlighting. GTK's adw.EntryRow automatically receives
// focus and selects text when the window is presented. A delay ensures GTK's
// internal focus handling completes first.
func (w *MainWindow) clearFocusAndSelection() {
	glib.TimeoutAdd(focusClearDelayMs, func() bool {
		if !w.window.IsVisible() {
			return false
		}
		w.window.SetFocus(nil)
		if w.profileEditor != nil {
			w.profileEditor.ClearSelection()
		}
		return false
	})
}

// Window returns the underlying GTK window.
func (w *MainWindow) Window() *adw.ApplicationWindow {
	return w.window
}

// GetStatsDisplay returns the stats display widget for external updates.
func (w *MainWindow) GetStatsDisplay() *StatsDisplay {
	return w.statsDisplay
}

// triggerConnect initiates a connection from external sources (e.g., system tray).
// It uses the currently selected profile, and does nothing while a connection
// is already up, in progress or being stopped.
func (w *MainWindow) triggerConnect() {
	if w.disconnecting || !w.deps.VPNController.CanConnect() {
		slog.Info("Ignoring connect request: a connection is already active",
			"state", w.deps.VPNController.GetState())
		return
	}
	w.connect()
}

// triggerDisconnect terminates the VPN connection from external sources (e.g.,
// system tray), or cancels a reconnect that is waiting for its next attempt.
func (w *MainWindow) triggerDisconnect() {
	if w.reconnectWaiting() {
		w.stopReconnect()
		return
	}
	w.disconnect()
}

// reconnectWaiting reports whether a reconnect sequence is between attempts.
// The window then shows Reconnecting, but the controller is Disconnected or
// Failed and has no process for Disconnect to stop.
func (w *MainWindow) reconnectWaiting() bool {
	return w.deps.ReconnectManager != nil &&
		w.deps.ReconnectManager.GetAttemptCount() > 0 &&
		!w.deps.VPNController.CanDisconnect()
}

// stopReconnect cancels the pending reconnect and shows the state the tunnel is
// really in. No state change follows a cancel, so nothing else would replace
// the Reconnecting display.
func (w *MainWindow) stopReconnect() {
	w.deps.ReconnectManager.Cancel()
	w.showActualState()
}

// abandonReconnect ends a reconnect sequence whose profile was deleted or can
// no longer reconnect on its own. An attempt already in flight is left to finish.
func (w *MainWindow) abandonReconnect() {
	if w.reconnectWaiting() {
		w.stopReconnect()
		return
	}
	w.deps.ReconnectManager.Cancel()
}

// handleReconnectGaveUp marshals reconnectGaveUp onto the main thread, dropping
// it if a newer connection has started by then: the old failure would
// interrupt a connection the user has already moved on to.
func (w *MainWindow) handleReconnectGaveUp(err error) {
	connection := w.connection.current()
	w.scheduleOnMain(func() {
		if !w.connection.isCurrent(connection) {
			slog.Debug("Dropping reconnect failure from a superseded connection", "error", err)
			return
		}
		w.reconnectGaveUp(err)
	})
}

// reconnectGaveUp reports a reconnect sequence that stopped without a state
// change of its own, such as a password missing from the keyring: it says why
// and replaces the Reconnecting display. Must run on the GTK main thread.
func (w *MainWindow) reconnectGaveUp(err error) {
	w.showActualState()
	w.showError("Reconnect Failed", err.Error())
}

// showInitialState adopts a tunnel that was already up when the window was
// created: the helper daemon outlives the GUI, and no state change announces a
// connection that does not change. A Failed state left by an earlier session
// shows as Disconnected, because its error is no longer available to explain it.
func (w *MainWindow) showInitialState() {
	state := w.deps.VPNController.GetState()
	if state == vpn.StateFailed {
		state = vpn.StateDisconnected
	}
	w.showState(state)
	if !state.IsTerminal() {
		w.adoptInitialProfile()
	}

	if state != vpn.StateConnected {
		return
	}
	if ip := w.deps.VPNController.GetAssignedIP(); ip != "" && w.statusDisplay != nil {
		w.statusDisplay.SetAssignedIP(ip)
	}
	if w.statsDisplay != nil {
		w.showStats(w.deps.InitialConnectedSince)
	}
}

// adoptInitialProfile makes the profile of an existing tunnel the active one,
// so the tunnel is shown under its name and reconnected if it drops. The tunnel
// stays unnamed when its profile is unknown or no longer stored.
func (w *MainWindow) adoptInitialProfile() {
	if w.deps.InitialProfileID == "" {
		return
	}
	p, err := w.deps.ProfileStore.Load(w.deps.InitialProfileID)
	if err != nil {
		slog.Warn("Cannot load the profile of the existing tunnel",
			"profile_id", w.deps.InitialProfileID, "error", err)
		return
	}

	w.connectingProfile = p
	w.showStatusProfile(p.Name)
	if w.profileList != nil {
		w.profileList.SetConnected(w.connectedProfileID(w.deps.VPNController.GetState()))
	}
	if w.deps.Tray != nil {
		w.deps.Tray.SetProfileName(p.Name)
	}
	if w.deps.ReconnectManager != nil {
		w.deps.ReconnectManager.StoreConnectedProfile(p)
	}
}

// showActualState shows the controller's own state in the status display, the
// connect button and the tray, replacing a Reconnecting display. Must run on
// the GTK main thread.
func (w *MainWindow) showActualState() {
	w.showState(w.deps.VPNController.GetState())
}

// showState shows state in the status display, the connect button and the
// tray. Must run on the GTK main thread.
func (w *MainWindow) showState(state vpn.ConnectionState) {
	if w.statusDisplay != nil {
		w.statusDisplay.SetState(state)
	}
	w.updateConnectButton(state)
	if w.deps.Tray != nil {
		w.deps.Tray.SetState(state)
	}
}

// selectProfileByID selects the profile with the given ID.
// This is used for auto-connect functionality.
func (w *MainWindow) selectProfileByID(profileID string) {
	if w.profileList == nil {
		slog.Error("Cannot select profile: profile list not initialized")
		return
	}
	w.profileList.SelectProfile(profileID)
}

// OnProfileConnecting registers a callback that is called when a profile connection is initiated.
// The callback receives the profile ID being connected to.
func (w *MainWindow) OnProfileConnecting(callback func(profileID string)) {
	w.onProfileConnecting = callback
}

// openBrowser opens the given URL in the default browser for SAML authentication.
func (w *MainWindow) openBrowser(url string) {
	slog.Info("Opening browser for SAML authentication", "url", url)

	// Basic validation - ensure it's an HTTP(S) URL
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		slog.Warn("Invalid URL scheme, skipping browser launch", "url", url)
		return
	}

	// Use GIO's AppInfo to launch URL in default browser
	// This is more reliable across different desktop environments
	if err := gio.AppInfoLaunchDefaultForURI(url, nil); err != nil {
		slog.Error("Failed to open browser", "error", err)
		w.showError("Browser Error", "Failed to open browser for SAML authentication: "+err.Error())
	}
}

// showStats reveals the traffic statistics of a connected tunnel and starts
// collecting them. since is when a tunnel that was already up was established,
// zero for a new one. Must run on the GTK main thread.
func (w *MainWindow) showStats(since time.Time) {
	w.statsDisplay.SetVisible(true)
	w.startStatsCollector(since)
}

// startStatsCollector starts the stats collector for the current VPN interface.
// It registers callbacks to update the stats display and tray menu.
// Uses retries because interface detection may still be in progress when StateConnected is reached.
func (w *MainWindow) startStatsCollector(since time.Time) {
	if w.deps.StatsCollector == nil {
		return
	}

	// Register stats update callback (safe to call multiple times - just updates the callback)
	// The callback runs on the polling goroutine, so UI updates must be marshaled to main thread
	w.deps.StatsCollector.OnStats(func(s stats.NetworkStats) {
		// Update stats display widget (already marshals via glib.IdleAdd internally)
		w.statsDisplay.SetStats(s)

		// Update tray menu - must marshal to GTK main thread
		if w.deps.Tray != nil {
			glib.IdleAdd(func() {
				w.deps.Tray.SetStats(s)
			})
		}
	})

	// Try to start the collector with retries (interface detection is async)
	go w.startStatsCollectorWithRetry(since)
}

// startStatsCollectorWithRetry attempts to start the stats collector with retries.
// Interface detection runs asynchronously after StateConnected, so we retry if interface isn't ready.
func (w *MainWindow) startStatsCollectorWithRetry(since time.Time) {
	const (
		maxRetries = 10
		maxBackoff = 2 * time.Second
	)
	backoff := 200 * time.Millisecond

	for i := 0; i < maxRetries; i++ {
		ifaceName := w.deps.VPNController.GetInterface()
		if ifaceName != "" {
			if err := w.deps.StatsCollector.Start(ifaceName, since); err != nil {
				slog.Warn("Failed to start stats collector", "interface", ifaceName, "error", err)
			} else {
				slog.Debug("Stats collector started", "interface", ifaceName, "attempt", i+1)
			}
			return
		}

		// Check if still connected before retrying
		state := w.deps.VPNController.GetState()
		if state != vpn.StateConnected {
			slog.Debug("Stats collector retry aborted: no longer connected")
			return
		}

		time.Sleep(backoff)
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}

	slog.Debug("Stats collector not started: interface not detected after retries")
}

// stopStatsCollector stops the stats collector if it's running.
func (w *MainWindow) stopStatsCollector() {
	if w.deps.StatsCollector == nil {
		return
	}
	w.deps.StatsCollector.Stop()
}
