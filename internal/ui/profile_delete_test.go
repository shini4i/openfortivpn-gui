package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
)

func TestPerformDeleteProfile(t *testing.T) {
	const deletedID, editedID = "3f8a1c6e-1d2b-4c9a-8e7f-0a1b2c3d4e5f", "550e8400-e29b-41d4-a716-446655440000"

	// newWindow returns a window editing a profile other than the deleted one.
	// Reloading the list fails, so a reload shows up as an error.
	newWindow := func(store *fakeProfileStore, kr *fakeKeyring) (*MainWindow, *[]string) {
		store.listErr = errors.New("list reloaded")
		var shown []string
		w := &MainWindow{
			deps:            &MainWindowDeps{ProfileStore: store, KeyringStore: kr},
			profileList:     &ProfileList{},
			selectedProfile: &profile.Profile{ID: editedID},
		}
		w.presentError = func(_, message string) { shown = append(shown, message) }
		return w, &shown
	}

	t.Run("another profile being edited is left alone", func(t *testing.T) {
		kr := &fakeKeyring{}
		w, shown := newWindow(&fakeProfileStore{}, kr)

		w.performDeleteProfile(&profile.Profile{ID: deletedID, AuthMethod: profile.AuthMethodPassword})

		assert.Empty(t, *shown, "reloading the list would replace the editor's unsaved changes")
		assert.Equal(t, editedID, w.selectedProfile.ID)
		assert.Equal(t, []string{deletedID}, kr.deleted)
	})

	t.Run("a password left in the keyring is reported", func(t *testing.T) {
		w, shown := newWindow(&fakeProfileStore{}, &fakeKeyring{delErr: errors.New("keyring is locked")})

		w.performDeleteProfile(&profile.Profile{ID: deletedID, AuthMethod: profile.AuthMethodPassword})

		if assert.Len(t, *shown, 1) {
			assert.Contains(t, (*shown)[0], "keyring is locked")
		}
	})

	t.Run("a profile without a password reports no keyring failure", func(t *testing.T) {
		w, shown := newWindow(&fakeProfileStore{}, &fakeKeyring{delErr: errors.New("no keyring service")})

		w.performDeleteProfile(&profile.Profile{ID: deletedID, AuthMethod: profile.AuthMethodSAML})

		assert.Empty(t, *shown)
	})

	t.Run("a profile whose file is already gone is cleaned up", func(t *testing.T) {
		kr := &fakeKeyring{}
		w, shown := newWindow(&fakeProfileStore{deleteErr: profile.ErrStoreNotFound}, kr)

		w.performDeleteProfile(&profile.Profile{ID: deletedID, AuthMethod: profile.AuthMethodPassword})

		assert.Empty(t, *shown)
		assert.Equal(t, []string{deletedID}, kr.deleted)
	})

	t.Run("a profile that could not be deleted keeps its password", func(t *testing.T) {
		kr := &fakeKeyring{}
		w, shown := newWindow(&fakeProfileStore{deleteErr: errors.New("read-only")}, kr)

		w.performDeleteProfile(&profile.Profile{ID: deletedID, AuthMethod: profile.AuthMethodPassword})

		assert.Equal(t, []string{"read-only"}, *shown)
		assert.Empty(t, kr.deleted)
	})
}

func TestProfileList_Untrack(t *testing.T) {
	a, b, c := &profile.Profile{ID: "a"}, &profile.Profile{ID: "b"}, &profile.Profile{ID: "c"}
	pl := &ProfileList{
		profiles:   []*profile.Profile{a, b, c},
		profileMap: map[string]*profileRow{"a": {profile: a}, "b": {profile: b}, "c": {profile: c}},
	}

	assert.Same(t, b, pl.untrack("b").profile)

	assert.Equal(t, []*profile.Profile{a, c}, pl.profiles, "rows are looked up by position")
	assert.Nil(t, pl.GetProfileByID("b"))
	assert.Nil(t, pl.untrack("b"), "already gone")
}

func TestProfileEditor_Save(t *testing.T) {
	for name, tt := range map[string]struct {
		err       error
		wantDirty bool
	}{
		"a failed save can be retried":        {errors.New("disk full"), true},
		"a successful save has nothing to do": {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			pe := &ProfileEditor{isDirty: true}
			pe.OnSave(func(*profile.Profile) error { return tt.err })

			pe.save(&profile.Profile{ID: "a"})

			assert.Equal(t, tt.wantDirty, pe.isDirty)
		})
	}
}

// GTK reports the selected row again when it regains focus or is clicked.
func TestOpenProfile_ReselectingKeepsTheEditor(t *testing.T) {
	w := &MainWindow{deps: &MainWindowDeps{}, selectedProfile: &profile.Profile{ID: "a"}}

	// There is no editor, so loading the profile into it would panic.
	assert.NotPanics(t, func() { w.openProfile(&profile.Profile{ID: "a"}) })
}
