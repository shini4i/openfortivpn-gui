package ui

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/shini4i/openfortivpn-gui/internal/profile"
)

func TestUnreadableProfiles(t *testing.T) {
	one := []profile.ListError{{ProfileID: "a", Err: errors.New("invalid character")}}
	two := append(one, profile.ListError{ProfileID: "b", Err: errors.New("permission denied")})

	assert.Equal(t, "1 profile could not be read", unreadableProfilesTitle(one))
	assert.Equal(t, "2 profiles could not be read", unreadableProfilesTitle(two))
	assert.Equal(t, "a.json: invalid character\n\nb.json: permission denied", unreadableProfilesDetails(two))
}
