package ui

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
)

// unreadableProfilesBanner tells the user about profile files that could not be
// read and are therefore missing from the list.
type unreadableProfilesBanner struct {
	banner *adw.Banner
	errs   []profile.ListError
}

// newUnreadableProfilesBanner creates the hidden banner. Its Details button
// opens a dialog in w naming each file and what is wrong with it.
func newUnreadableProfilesBanner(w *MainWindow) *unreadableProfilesBanner {
	b := &unreadableProfilesBanner{banner: adw.NewBanner("")}
	b.banner.SetButtonLabel("Details")
	b.banner.ConnectButtonClicked(func() {
		w.showError("Unreadable Profiles",
			"These files in "+w.deps.ConfigManager.GetProfilesPath()+" are not listed:\n\n"+unreadableProfilesDetails(b.errs))
	})
	return b
}

// show reveals the banner for errs, or hides it when there are none. Must run on
// the GTK main thread.
func (b *unreadableProfilesBanner) show(errs []profile.ListError) {
	for _, err := range errs {
		slog.Warn("Failed to load profile", "profile_id", err.ProfileID, "error", err.Err)
	}
	b.errs = errs
	b.banner.SetTitle(unreadableProfilesTitle(errs))
	b.banner.SetRevealed(len(errs) > 0)
}

// unreadableProfilesTitle returns the banner text for errs.
func unreadableProfilesTitle(errs []profile.ListError) string {
	if len(errs) == 1 {
		return "1 profile could not be read"
	}
	return fmt.Sprintf("%d profiles could not be read", len(errs))
}

// unreadableProfilesDetails names each unreadable file and its error.
func unreadableProfilesDetails(errs []profile.ListError) string {
	lines := make([]string, 0, len(errs))
	for _, err := range errs {
		lines = append(lines, err.ProfileID+".json: "+err.Err.Error())
	}
	return strings.Join(lines, "\n\n")
}
