package ui

import (
	"slices"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
)

// dimmedOpacity is used for subtle dimming of secondary UI elements.
// Using SetOpacity instead of dim-label CSS class to ensure visibility in dark themes.
const dimmedOpacity = 0.7

// ProfileList displays a list of VPN profiles in the sidebar.
type ProfileList struct {
	widget *gtk.Box
	list   *gtk.ListBox

	// Profile data
	profiles   []*profile.Profile
	profileMap map[string]*profileRow

	// connectedID is the profile whose tunnel is up, empty when there is none.
	connectedID string

	// Callbacks
	onSelected  func(p *profile.Profile)
	onActivated func()
	onDeleted   func(p *profile.Profile)
}

// profileRow holds the GTK row and associated profile data.
type profileRow struct {
	row           *gtk.ListBoxRow
	profile       *profile.Profile
	titleLabel    *gtk.Label
	subtitleLabel *gtk.Label
	connectedIcon *gtk.Image
}

// NewProfileList creates a new profile list widget.
func NewProfileList() *ProfileList {
	pl := &ProfileList{
		profileMap: make(map[string]*profileRow),
	}

	pl.setupWidget()
	return pl
}

// setupWidget creates the profile list UI.
func (pl *ProfileList) setupWidget() {
	// Create container box
	pl.widget = gtk.NewBox(gtk.OrientationVertical, 0)

	// Create list box
	pl.list = gtk.NewListBox()
	pl.list.SetSelectionMode(gtk.SelectionSingle)
	pl.list.AddCSSClass("navigation-sidebar")

	// Handle selection changes
	pl.list.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil {
			return
		}

		// Find the profile for this row by comparing row indices
		rowIndex := row.Index()
		if rowIndex >= 0 && rowIndex < len(pl.profiles) {
			p := pl.profiles[rowIndex]
			if pl.onSelected != nil {
				pl.onSelected(p)
			}
		}
	})

	pl.list.ConnectRowActivated(func(*gtk.ListBoxRow) {
		if pl.onActivated != nil {
			pl.onActivated()
		}
	})

	// Add placeholder for empty state
	pl.list.SetPlaceholder(pl.createEmptyPlaceholder())

	pl.widget.Append(pl.list)
}

// createEmptyPlaceholder creates a placeholder widget for when there are no profiles.
func (pl *ProfileList) createEmptyPlaceholder() gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.SetVAlign(gtk.AlignCenter)
	box.SetHAlign(gtk.AlignCenter)
	box.SetMarginTop(24)
	box.SetMarginBottom(24)
	box.SetMarginStart(12)
	box.SetMarginEnd(12)

	icon := gtk.NewImageFromIconName("network-vpn-symbolic")
	icon.SetPixelSize(64)
	icon.SetOpacity(dimmedOpacity) // Subtle dimming without being invisible in dark themes
	box.Append(icon)

	label := gtk.NewLabel("No Profiles")
	label.AddCSSClass("title-2")
	box.Append(label)

	sublabel := gtk.NewLabel("Click + to add a VPN profile")
	sublabel.SetOpacity(dimmedOpacity) // Subtle dimming without being invisible in dark themes
	box.Append(sublabel)

	return box
}

// SetProfiles updates the profile list with new profiles.
func (pl *ProfileList) SetProfiles(profiles []*profile.Profile) {
	// Clear existing rows
	pl.clearRows()

	pl.profiles = profiles
	pl.profileMap = make(map[string]*profileRow)

	// Add rows for each profile
	for _, p := range profiles {
		pl.addProfileRow(p)
	}
}

// clearRows removes all rows from the list.
func (pl *ProfileList) clearRows() {
	for {
		row := pl.list.RowAtIndex(0)
		if row == nil {
			break
		}
		pl.list.Remove(row)
	}
}

// addProfileRow adds a single profile row to the list.
func (pl *ProfileList) addProfileRow(p *profile.Profile) {
	row := gtk.NewListBoxRow()
	row.SetActivatable(true)

	// Main horizontal container
	hbox := gtk.NewBox(gtk.OrientationHorizontal, 12)
	hbox.SetMarginTop(8)
	hbox.SetMarginBottom(8)
	hbox.SetMarginStart(4)

	// Vertical box for title and subtitle (expands)
	textBox := gtk.NewBox(gtk.OrientationVertical, 2)
	textBox.SetVAlign(gtk.AlignCenter)
	textBox.SetHExpand(true)

	titleLabel := gtk.NewLabel(p.Name)
	titleLabel.SetXAlign(0)
	titleLabel.SetEllipsize(pango.EllipsizeEnd)
	titleLabel.AddCSSClass("heading")
	textBox.Append(titleLabel)

	// Show description if available, otherwise show host
	subtitle := p.Host
	if p.Description != "" {
		subtitle = p.Description
	}
	subtitleLabel := gtk.NewLabel(subtitle)
	subtitleLabel.AddCSSClass("caption")
	subtitleLabel.SetOpacity(dimmedOpacity) // Subtle dimming without being invisible
	subtitleLabel.SetXAlign(0)
	subtitleLabel.SetEllipsize(pango.EllipsizeEnd)
	textBox.Append(subtitleLabel)

	hbox.Append(textBox)

	// Shield marking the profile whose tunnel is up
	connectedIcon := gtk.NewImageFromIconName("network-vpn-symbolic")
	connectedIcon.AddCSSClass("success")
	connectedIcon.SetTooltipText("Connected")
	connectedIcon.SetVisible(p.ID == pl.connectedID)
	hbox.Append(connectedIcon)

	// Delete button (suffix)
	deleteButton := gtk.NewButtonFromIconName("edit-delete-symbolic")
	deleteButton.SetVAlign(gtk.AlignCenter)
	deleteButton.AddCSSClass("flat")
	deleteButton.SetOpacity(dimmedOpacity)
	deleteButton.SetTooltipText("Delete Profile")

	// Capture the profile for the closure. UpdateProfile refreshes the entry in
	// profileMap on edit but cannot reach this captured variable, so resolve the
	// current profile by ID at click time (see profileForDeletion) instead of
	// handing the callback a pre-edit pointer.
	captured := p
	deleteButton.ConnectClicked(func() {
		if pl.onDeleted != nil {
			pl.onDeleted(pl.profileForDeletion(captured))
		}
	})
	hbox.Append(deleteButton)

	row.SetChild(hbox)

	// Store mapping
	pl.profileMap[p.ID] = &profileRow{
		row:           row,
		profile:       p,
		titleLabel:    titleLabel,
		subtitleLabel: subtitleLabel,
		connectedIcon: connectedIcon,
	}

	pl.list.Append(row)
}

// SetConnected marks the profile with the given ID as the one whose tunnel is
// up. An empty ID clears the mark. Must be called on the GTK main thread.
func (pl *ProfileList) SetConnected(id string) {
	pl.connectedID = id
	for rowID, pr := range pl.profileMap {
		pr.connectedIcon.SetVisible(rowID == id)
	}
}

// SelectProfile selects the profile with the given ID.
func (pl *ProfileList) SelectProfile(id string) {
	if pr, ok := pl.profileMap[id]; ok {
		pl.list.SelectRow(pr.row)
	}
}

// ClearSelection deselects any currently selected profile.
func (pl *ProfileList) ClearSelection() {
	pl.list.UnselectAll()
}

// GetSelectedProfile returns the currently selected profile, or nil if none.
func (pl *ProfileList) GetSelectedProfile() *profile.Profile {
	row := pl.list.SelectedRow()
	if row == nil {
		return nil
	}

	// Use row index to find the profile
	rowIndex := row.Index()
	if rowIndex >= 0 && rowIndex < len(pl.profiles) {
		return pl.profiles[rowIndex]
	}

	return nil
}

// OnProfileSelected registers a callback for when a profile is selected.
func (pl *ProfileList) OnProfileSelected(callback func(p *profile.Profile)) {
	pl.onSelected = callback
}

// OnProfileActivated registers a callback for when the user clicks a profile or
// presses Enter on it, even if it is already selected. A selection made by the
// app does not call it.
func (pl *ProfileList) OnProfileActivated(callback func()) {
	pl.onActivated = callback
}

// OnProfileDeleted registers a callback for when a profile delete is requested.
func (pl *ProfileList) OnProfileDeleted(callback func(p *profile.Profile)) {
	pl.onDeleted = callback
}

// Widget returns the root GTK widget for the profile list.
func (pl *ProfileList) Widget() gtk.Widgetter {
	return pl.widget
}

// UpdateProfile updates the display of a specific profile in the list.
func (pl *ProfileList) UpdateProfile(p *profile.Profile) {
	if pr, ok := pl.profileMap[p.ID]; ok {
		// Update custom labels (SetTitle/SetSubtitle don't work with custom child)
		pr.titleLabel.SetText(p.Name)

		// Show description if available, otherwise show host
		subtitle := p.Host
		if p.Description != "" {
			subtitle = p.Description
		}
		pr.subtitleLabel.SetText(subtitle)

		pr.profile = p

		// Keep pl.profiles in sync with the map. Row selection indexes into
		// pl.profiles (ConnectRowSelected, GetSelectedProfile); without this the
		// slice would keep the pre-edit pointer, so re-selecting an edited
		// profile would serve stale data and a later connect would silently
		// persist the pre-edit values, reverting the saved change.
		pl.syncProfileInSlice(p)
	}
}

// RemoveProfile removes the row of the profile with the given ID and leaves the
// selection alone. Unknown IDs are ignored.
func (pl *ProfileList) RemoveProfile(id string) {
	if pr := pl.untrack(id); pr != nil {
		pl.list.Remove(pr.row)
	}
}

// untrack drops the profile with the given ID from the list's bookkeeping and
// returns its row, or nil when the list does not track it.
func (pl *ProfileList) untrack(id string) *profileRow {
	pr := pl.profileMap[id]
	if pr == nil {
		return nil
	}
	delete(pl.profileMap, id)
	pl.profiles = slices.DeleteFunc(pl.profiles, func(p *profile.Profile) bool { return p.ID == id })
	return pr
}

// syncProfileInSlice replaces the entry in pl.profiles whose ID matches p with
// p itself, so the slice stays consistent with profileMap. It is a no-op when
// no entry matches.
func (pl *ProfileList) syncProfileInSlice(p *profile.Profile) {
	for i, existing := range pl.profiles {
		if existing.ID == p.ID {
			pl.profiles[i] = p
			return
		}
	}
}

// profileForDeletion resolves the freshest profile to hand to the delete
// callback. The delete button closure captures the profile pointer at row
// creation; after an edit, profileMap holds the refreshed pointer while the
// captured one is stale (e.g. an outdated name in the confirmation dialog).
// Resolve via the map by ID, falling back to the captured pointer when the row
// is no longer tracked so deletion always has a target.
func (pl *ProfileList) profileForDeletion(captured *profile.Profile) *profile.Profile {
	if pr, ok := pl.profileMap[captured.ID]; ok && pr.profile != nil {
		return pr.profile
	}
	return captured
}

// GetProfileByID returns the profile with the given ID, or nil if not found.
func (pl *ProfileList) GetProfileByID(id string) *profile.Profile {
	if pr, ok := pl.profileMap[id]; ok {
		return pr.profile
	}
	return nil
}
