// Package ui provides the GTK4/libadwaita user interface for openfortivpn-gui.
package ui

import (
	"context"
	"io"
	"log/slog"
	"os/exec"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/shini4i/openfortivpn-gui/internal/client"
	"github.com/shini4i/openfortivpn-gui/internal/config"
	"github.com/shini4i/openfortivpn-gui/internal/keyring"
	"github.com/shini4i/openfortivpn-gui/internal/profile"
	"github.com/shini4i/openfortivpn-gui/internal/reconnect"
	"github.com/shini4i/openfortivpn-gui/internal/stats"
	"github.com/shini4i/openfortivpn-gui/internal/vpn"
)

const (
	// AppID is the application identifier following reverse DNS notation.
	AppID = "com.github.shini4i.openfortivpn-gui"
)

// Version is the application version, set at build time via ldflags.
var Version = "dev"

// App represents the main application controller.
// It manages the GTK application lifecycle and wires together all components.
type App struct {
	app    *adw.Application
	window *MainWindow
	tray   *TrayIcon

	// Services
	configManager *config.Manager
	profileStore  *profile.Store
	keyringStore  keyring.Store
	vpnController vpn.VPNController

	// usingHelper indicates if we're using the helper daemon (for proper cleanup)
	usingHelper bool

	// initialProfileID names the profile of a tunnel the helper daemon already
	// had up at startup, empty when there was none.
	initialProfileID string
	// initialConnectedSince is when that tunnel came up, zero when unknown.
	initialConnectedSince time.Time

	// Notification manager
	notifier *Notifier

	// Stats collector for network traffic statistics
	statsCollector *stats.Collector

	// Application-level context for VPN operations
	ctx       context.Context
	ctxCancel context.CancelFunc

	// activated is set by the first activation, so startup runs only once.
	activated bool
}

// AppConfig holds configuration for creating a new App instance.
type AppConfig struct {
	// OpenfortivpnPath overrides the openfortivpn binary path from the stored
	// configuration. Empty means use the configured path.
	OpenfortivpnPath string
}

// NewApp creates a new application instance with the given configuration.
func NewApp(cfg *AppConfig) (*App, error) {
	// Initialize config manager
	configManager, err := config.NewManager()
	if err != nil {
		return nil, err
	}

	// Initialize profile store
	profileStore, err := profile.NewStore(configManager.GetProfilesPath())
	if err != nil {
		return nil, err
	}

	// Initialize keyring store
	keyringStore := keyring.NewSystemKeyring()

	// Determine the openfortivpn path: an explicit AppConfig value overrides
	// the stored configuration, which in turn overrides a plain PATH lookup.
	openfortivpnPath := cfg.OpenfortivpnPath
	if openfortivpnPath == "" {
		openfortivpnPath = configManager.GetConfig().OpenFortiVPNPath
	}
	configuredPath := openfortivpnPath

	// Validate the openfortivpn binary can be found
	resolvedPath, err := resolveOpenfortivpnPath(openfortivpnPath)
	if err != nil {
		slog.Warn("openfortivpn not found", "path", openfortivpnPath, "error", err)
		// Fall back to the bare name: both pkexec and exec.Command resolve it
		// against PATH at exec time, so a later install works without a restart.
		openfortivpnPath = "openfortivpn"
	} else {
		openfortivpnPath = resolvedPath
		slog.Debug("openfortivpn found", "path", openfortivpnPath)
	}

	// Create application-level context for VPN operations
	ctx, cancel := context.WithCancel(context.Background())

	// Initialize VPN controller - prefer helper daemon if available
	var vpnController vpn.VPNController
	var usingHelper bool
	var initialProfileID string
	var initialConnectedSince time.Time

	if client.IsHelperAvailable() {
		helperClient, err := client.NewHelperClient()
		if err != nil {
			slog.Warn("Helper daemon available but connection failed, falling back to pkexec mode",
				"error", err)
			vpnController = vpn.NewController(openfortivpnPath)
		} else {
			slog.Info("Using helper daemon for VPN operations (no password prompts)")
			// The daemon resolves its own binary and is never told this path —
			// accepting one over the socket would let any group member choose
			// what runs as root. Say so rather than ignoring the setting.
			if configuredPath != "" {
				slog.Warn("openfortivpn_path is not used in helper mode; set the daemon's -openfortivpn flag instead",
					"openfortivpn_path", configuredPath)
			}
			vpnController = helperClient
			usingHelper = true
			initialProfileID = helperClient.InitialProfileID()
			initialConnectedSince = helperClient.InitialConnectedSince()
		}
	} else {
		slog.Info("Helper daemon not available, using pkexec mode (password prompts required)")
		vpnController = vpn.NewController(openfortivpnPath)
	}

	// Initialize stats collector
	statsCollector := stats.NewCollector(0) // Use default poll interval

	app := &App{
		configManager:         configManager,
		profileStore:          profileStore,
		keyringStore:          keyringStore,
		vpnController:         vpnController,
		usingHelper:           usingHelper,
		initialProfileID:      initialProfileID,
		initialConnectedSince: initialConnectedSince,
		statsCollector:        statsCollector,
		ctx:                   ctx,
		ctxCancel:             cancel,
	}

	return app, nil
}

// Run starts the GTK application and blocks until it exits.
// Returns the exit code from the GTK application.
func (a *App) Run(args []string) int {
	a.app = adw.NewApplication(AppID, gio.ApplicationDefaultFlags)

	a.app.ConnectActivate(func() {
		a.onActivate()
	})

	// Handle shutdown
	a.app.ConnectShutdown(func() {
		a.onShutdown()
	})

	return a.app.Run(args)
}

// onActivate starts the app, in tray-only mode (window hidden) when a tray and
// profiles exist. GApplication activates the running instance again on every
// later launch; those activations only present the window.
func (a *App) onActivate() {
	if a.activated {
		a.window.Present()
		return
	}
	a.activated = true

	// register application actions
	a.registerActions()

	// ensure UI components exist before VPN connection is established
	a.ensureNotifier()
	hasTray := a.ensureTray()

	// Created even when hidden, so the VPN callbacks are registered.
	a.ensureWindow()
	// Only the tray needs the app to outlive its window. Without one, closing
	// the window quits (see setupWindow) instead of leaving an invisible process.
	if hasTray {
		a.app.Hold()
	}

	hasProfiles := a.hasProfiles()
	if hasProfiles {
		a.tryAutoConnect()
	}

	// Tray mode requires an initialized tray and existing profiles
	if !hasTray || !hasProfiles {
		a.window.Present()
		return
	}

	slog.Debug("Starting in tray-only mode")
}

// tryAutoConnect attempts to automatically connect to the default profile on startup.
// This is called only when AutoConnect is enabled and a default profile is configured.
func (a *App) tryAutoConnect() {
	cfg := a.configManager.GetConfig()
	if !cfg.AutoConnect {
		return
	}

	if cfg.DefaultProfileID == "" {
		slog.Debug("Auto-connect enabled but no default profile configured")
		return
	}

	// Verify the profile exists before scheduling connection
	if _, err := a.profileStore.Load(cfg.DefaultProfileID); err != nil {
		slog.Warn("Auto-connect profile not found", "profile_id", cfg.DefaultProfileID, "error", err)
		return
	}

	// Capture profile ID for closure to avoid race conditions
	profileID := cfg.DefaultProfileID
	slog.Info("Auto-connecting to default profile", "profile_id", profileID)

	// Select the profile and trigger connection
	// Using glib.IdleAdd to ensure GTK operations happen on main thread
	glib.IdleAdd(func() {
		if a.window != nil {
			a.window.selectProfileByID(profileID)
			a.window.triggerConnect()
		}
	})
}

// registerActions registers the application-level actions for menu items.
func (a *App) registerActions() {
	// About action
	aboutAction := gio.NewSimpleAction("about", nil)
	aboutAction.ConnectActivate(func(param *glib.Variant) {
		a.ShowAboutDialog()
	})
	a.app.AddAction(aboutAction)

	// Preferences action
	prefsAction := gio.NewSimpleAction("preferences", nil)
	prefsAction.ConnectActivate(func(param *glib.Variant) {
		a.ShowPreferencesDialog()
	})
	a.app.AddAction(prefsAction)

	// Quit action
	quitAction := gio.NewSimpleAction("quit", nil)
	quitAction.ConnectActivate(func(param *glib.Variant) {
		a.Quit()
	})
	a.app.AddAction(quitAction)

	// Register keyboard shortcuts
	a.registerAccelerators()
}

// registerAccelerators sets up keyboard shortcuts for common actions.
func (a *App) registerAccelerators() {
	// Quit: Ctrl+Q
	a.app.SetAccelsForAction("app.quit", []string{"<Control>q"})

	// Preferences: Ctrl+comma (standard GNOME shortcut)
	a.app.SetAccelsForAction("app.preferences", []string{"<Control>comma"})
}

// GetVPNController returns the VPN controller instance.
// This is useful for testing and external state monitoring.
func (a *App) GetVPNController() vpn.VPNController {
	return a.vpnController
}

// GetProfileStore returns the profile store instance.
func (a *App) GetProfileStore() profile.StoreInterface {
	return a.profileStore
}

// GetConfigManager returns the config manager instance.
func (a *App) GetConfigManager() *config.Manager {
	return a.configManager
}

// Quit terminates the application gracefully.
func (a *App) Quit() {
	if a.app != nil {
		a.app.Quit()
	}
}

// ShowAboutDialog displays the application's about dialog.
func (a *App) ShowAboutDialog() {
	a.ensureWindow()
	if a.window == nil {
		slog.Error("Window unexpectedly nil after creation", "action", "about_dialog")
		return
	}

	about := adw.NewAboutDialog()
	about.SetApplicationName("OpenFortiVPN GUI")
	about.SetApplicationIcon("network-vpn-symbolic")
	about.SetDeveloperName("shini4i")
	about.SetVersion(Version)
	about.SetWebsite("https://github.com/shini4i/openfortivpn-gui")
	about.SetIssueURL("https://github.com/shini4i/openfortivpn-gui/issues")
	about.SetLicenseType(gtk.LicenseGPL30)
	about.SetComments("A GTK4 GUI client for Fortinet SSL VPN")
	about.AddLink("View License", "https://github.com/shini4i/openfortivpn-gui/blob/main/LICENSE")

	about.Present(a.window.window)
}

// ShowPreferencesDialog displays the application preferences window.
func (a *App) ShowPreferencesDialog() {
	a.ensureWindow()
	if a.window == nil {
		slog.Error("Window unexpectedly nil after creation", "action", "preferences_dialog")
		return
	}

	prefs := NewPreferencesWindow(a.window)

	// Load current values from config
	cfg := a.configManager.GetConfig()
	prefs.SetNotificationsEnabled(cfg.ShowNotifications)
	prefs.SetAutoConnect(cfg.AutoConnect)

	// Also sync notifier state with config value
	if a.notifier != nil {
		a.notifier.SetEnabled(cfg.ShowNotifications)
	}

	// Handle notification preference changes
	prefs.OnNotificationsChanged(func(enabled bool) {
		if a.notifier != nil {
			a.notifier.SetEnabled(enabled)
		}
		a.updateConfigField(func(cfg *config.Config) {
			cfg.ShowNotifications = enabled
		})
		slog.Info("Notifications setting changed", "enabled", enabled)
	})

	// Handle auto-connect preference changes
	prefs.OnAutoConnectChanged(func(enabled bool) {
		a.updateConfigField(func(cfg *config.Config) {
			cfg.AutoConnect = enabled
		})
		slog.Info("Auto-connect setting changed", "enabled", enabled)
	})

	prefs.Present()
}

// updateConfigField applies mutator to the config through UpdateField, which
// avoids read-modify-write races, and persists it. A failure is shown to the
// user, or the setting would revert on restart unannounced. Must run on the
// GTK main thread.
func (a *App) updateConfigField(mutator func(cfg *config.Config)) {
	if err := a.configManager.UpdateField(mutator); err != nil {
		slog.Error("Failed to persist config change", "error", err)
		if a.window != nil {
			a.window.showError("Error Saving Settings", err.Error())
		}
	}
}

// initTray initializes the system tray icon and its callbacks.
func (a *App) initTray() {
	a.tray = NewTrayIcon()

	// Set up tray callbacks (errors logged but not propagated - these are programmer errors
	// that should never occur since callbacks are always set before Run)
	if err := a.tray.OnConnect(func() {
		// Trigger connection from tray - window needed for callbacks but stays hidden
		glib.IdleAdd(func() {
			a.ensureWindow()
			if a.window == nil {
				slog.Error("Window unexpectedly nil after creation", "action", "tray_connect")
				return
			}
			a.window.triggerConnect()
		})
	}); err != nil {
		slog.Error("Failed to register tray OnConnect callback", "error", err)
	}

	if err := a.tray.OnDisconnect(func() {
		glib.IdleAdd(func() {
			// Disconnect doesn't require window, but ensure it exists for state display
			if a.window != nil {
				a.window.triggerDisconnect()
			} else {
				// Direct disconnect via controller when window doesn't exist
				if err := a.vpnController.Disconnect(context.Background()); err != nil {
					slog.Error("Tray disconnect error", "error", err)
				}
			}
		})
	}); err != nil {
		slog.Error("Failed to register tray OnDisconnect callback", "error", err)
	}

	if err := a.tray.OnShow(func() {
		glib.IdleAdd(func() {
			a.ensureWindow()
			if a.window == nil {
				slog.Error("Window unexpectedly nil after creation", "action", "tray_show")
				return
			}
			a.window.Present()
		})
	}); err != nil {
		slog.Error("Failed to register tray OnShow callback", "error", err)
	}

	if err := a.tray.OnQuit(func() {
		glib.IdleAdd(func() {
			a.Quit()
		})
	}); err != nil {
		slog.Error("Failed to register tray OnQuit callback", "error", err)
	}

	// Start tray in background (error logged but not fatal - tray is optional)
	go func() {
		if err := a.tray.Run(); err != nil {
			slog.Error("Tray icon error", "error", err)
		}
	}()
}

// onShutdown handles application shutdown, cleaning up resources.
func (a *App) onShutdown() {
	slog.Info("Application shutting down")

	// Stop stats collector
	if a.statsCollector != nil {
		a.statsCollector.Stop()
	}

	// Cancel the application context to signal VPN operations to terminate
	if a.ctxCancel != nil {
		a.ctxCancel()
	}

	// Disconnect VPN if connected (only in direct mode - helper manages its own connections)
	if !a.usingHelper {
		state := a.vpnController.GetState()
		if state.CanDisconnect() {
			slog.Info("Disconnecting VPN before shutdown")
			if err := a.vpnController.Disconnect(context.Background()); err != nil {
				slog.Error("Error disconnecting VPN", "error", err)
			}
		}
	}

	// Close helper client connection if using helper mode
	if a.usingHelper {
		if closer, ok := a.vpnController.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				slog.Error("Error closing helper client", "error", err)
			}
		}
	}

	// Stop system tray
	if a.tray != nil {
		a.tray.Quit()
	}

	slog.Info("Shutdown complete")
}

// hasProfiles checks if any VPN profiles are configured.
// Returns true if at least one profile exists, false otherwise.
func (a *App) hasProfiles() bool {
	result, err := a.profileStore.List()
	if err != nil {
		slog.Error("Error checking profiles for startup", "error", err)
		return false // Show window on error so user can see what's wrong
	}
	return len(result.Profiles) > 0
}

// ensureNotifier initializes the notifier if not present
func (a *App) ensureNotifier() {
	if a.notifier == nil {
		a.notifier = NewNotifier(a.app)
		cfg := a.configManager.GetConfig()
		a.notifier.SetEnabled(cfg.ShowNotifications)
	}
}

// ensureTray initializes a tray if supported and not yet created.
// Returns true only if a tray exists AND current environment supports it.
func (a *App) ensureTray() bool {
	if !hasTraySupport() {
		return false
	}

	if a.tray == nil {
		a.initTray()
	}

	return a.tray != nil
}

// reconnectConnect starts an automatic reconnect attempt. It records the
// in-flight profile as doConnect does, so a password rejected on an automatic
// attempt can be invalidated. Runs on the main thread (the reconnect manager
// schedules it there). Returns the controller's Connect error.
func (a *App) reconnectConnect(ctx context.Context, p *profile.Profile, password string) error {
	if a.window != nil {
		a.window.trackAttempt(p)
	}
	err := a.vpnController.Connect(ctx, p, &vpn.ConnectOptions{Password: password})
	// As in doConnect: a refusal may raise no state change to release it.
	if err != nil && a.window != nil {
		a.window.connectingProfile = nil
	}
	return err
}

// ensureWindow creates the main window if it doesn't exist.
// This enables lazy window creation for tray-only startup.
// Note: NewMainWindow always returns a valid pointer, but callers check
// for nil as a defensive measure in case of GTK threading issues.
func (a *App) ensureWindow() {
	if a.window == nil {
		// Create reconnect manager with config
		cfg := a.configManager.GetConfig()
		reconnectCfg := reconnect.Config{
			MaxAttempts:  cfg.MaxReconnectAttempts,
			DelaySeconds: cfg.ReconnectDelaySeconds,
		}
		// Wrap glib.IdleAdd to match the expected function signature
		scheduleOnMain := func(fn func()) {
			glib.IdleAdd(fn)
		}
		reconnectManager := reconnect.NewManager(reconnectCfg, scheduleOnMain)

		// Configure reconnect manager
		reconnectManager.SetPasswordProvider(a.keyringStore)
		reconnectManager.SetContext(a.ctx)
		reconnectManager.SetConnectFunc(a.reconnectConnect)
		reconnectManager.SetCallbacks(reconnect.Callbacks{
			OnReconnecting: func() {
				// Callbacks are handled by state change handler in window.go
			},
			OnFailed: func(err error) {
				// Reconnecting has stopped, so say why and show where the
				// tunnel actually ended up. The window marshals this to the
				// main thread and drops it if a newer connection has started.
				if a.window != nil {
					a.window.handleReconnectGaveUp(err)
				}
			},
		})

		a.window = NewMainWindow(a.app, &MainWindowDeps{
			ProfileStore:          a.profileStore,
			KeyringStore:          a.keyringStore,
			VPNController:         a.vpnController,
			ConfigManager:         a.configManager,
			Tray:                  a.tray,
			Notifier:              a.notifier,
			StatsCollector:        a.statsCollector,
			ReconnectManager:      reconnectManager,
			InitialProfileID:      a.initialProfileID,
			InitialConnectedSince: a.initialConnectedSince,
			Ctx:                   a.ctx,
		})

		if path, err := a.configManager.SetAsideMalformedFile(); err != nil {
			slog.Error("Malformed config file is still in place", "error", err)
			a.window.showError("Settings Reset",
				"The settings file could not be read, so the defaults are in use. Saving settings will overwrite it: "+err.Error())
		} else if path != "" {
			a.window.showError("Settings Reset",
				"The settings file could not be read, so the defaults are in use. The original was kept as "+path+".")
		}

		// Register callback to track which profile is being connected to
		// This updates DefaultProfileID for auto-connect feature
		a.window.OnProfileConnecting(func(profileID string) {
			a.updateConfigField(func(cfg *config.Config) {
				cfg.DefaultProfileID = profileID
			})
			slog.Debug("Updated default profile for auto-connect", "profile_id", profileID)
		})
	}
}

// resolveOpenfortivpnPath resolves the openfortivpn binary to an absolute path,
// preferring the configured location and falling back to a PATH lookup when it
// cannot be resolved. The fallback matters because the configured default
// (/usr/bin/openfortivpn) is wrong on distributions that install it elsewhere.
func resolveOpenfortivpnPath(configured string) (string, error) {
	if configured != "" {
		resolved, err := exec.LookPath(configured)
		if err == nil {
			return resolved, nil
		}
		slog.Debug("Configured openfortivpn path did not resolve, trying PATH",
			"path", configured, "error", err)
	}

	return exec.LookPath("openfortivpn")
}
