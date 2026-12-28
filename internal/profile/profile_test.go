package profile

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewProfile(t *testing.T) {
	p := NewProfile("Test VPN")

	assert.NotEmpty(t, p.ID)
	assert.Equal(t, "Test VPN", p.Name)
	assert.Equal(t, 443, p.Port)
	assert.Equal(t, AuthMethodPassword, p.AuthMethod)
	assert.True(t, p.SetDNS)
	assert.True(t, p.SetRoutes)
	assert.True(t, p.AutoReconnect)
}

func TestProfile_Validate(t *testing.T) {
	tests := []struct {
		name    string
		profile *Profile
		wantErr string
	}{
		{
			name: "valid password profile",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "",
		},
		{
			name: "valid SAML profile without username",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodSAML,
			},
			wantErr: "",
		},
		{
			name: "valid certificate profile",
			profile: &Profile{
				ID:             "550e8400-e29b-41d4-a716-446655440000",
				Name:           "Work VPN",
				Host:           "vpn.company.com",
				Port:           443,
				AuthMethod:     AuthMethodCertificate,
				ClientCertPath: "/path/to/cert.pem",
				ClientKeyPath:  "/path/to/key.pem",
			},
			wantErr: "",
		},
		{
			name: "valid profile with IP address",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "192.168.1.1",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "",
		},
		{
			name: "missing ID",
			profile: &Profile{
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "profile ID is required",
		},
		{
			name: "invalid ID format",
			profile: &Profile{
				ID:         "not-a-uuid",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid profile ID format",
		},
		{
			name: "missing name",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "profile name is required",
		},
		{
			name: "missing host",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "host is required",
		},
		{
			name: "invalid port - too low",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       0,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "port must be between 1 and 65535",
		},
		{
			name: "invalid port - too high",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       70000,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "port must be between 1 and 65535",
		},
		{
			name: "missing username for password auth",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
			},
			wantErr: "username is required for password/OTP authentication",
		},
		{
			name: "missing cert path for certificate auth",
			profile: &Profile{
				ID:            "550e8400-e29b-41d4-a716-446655440000",
				Name:          "Work VPN",
				Host:          "vpn.company.com",
				Port:          443,
				AuthMethod:    AuthMethodCertificate,
				ClientKeyPath: "/path/to/key.pem",
			},
			wantErr: "client certificate path is required",
		},
		{
			name: "missing key path for certificate auth",
			profile: &Profile{
				ID:             "550e8400-e29b-41d4-a716-446655440000",
				Name:           "Work VPN",
				Host:           "vpn.company.com",
				Port:           443,
				AuthMethod:     AuthMethodCertificate,
				ClientCertPath: "/path/to/cert.pem",
			},
			wantErr: "client key path is required",
		},
		{
			name: "invalid auth method",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: "invalid",
				Username:   "john.doe",
			},
			wantErr: "invalid authentication method",
		},
		{
			name: "invalid host - contains shell metacharacter semicolon",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.com;rm -rf /",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: invalid character",
		},
		{
			name: "invalid host - contains pipe",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.com|cat /etc/passwd",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: invalid character",
		},
		{
			name: "invalid host - contains newline",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn.com\nmalicious",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: contains control characters", // newline is ASCII 10, caught by control char check
		},
		{
			name: "invalid host - starts with hyphen",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "-vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: hostname cannot start or end with hyphen",
		},
		{
			name: "invalid host - contains space",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: invalid character",
		},
		{
			name: "invalid host - control character",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn\x00.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: contains control characters",
		},
		{
			name: "invalid host - IPv6 address",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "2001:db8::1",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: IPv6 addresses are not supported",
		},
		{
			name: "invalid host - IPv4-mapped IPv6 address",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "::ffff:192.0.2.1",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: IPv6 addresses are not supported",
		},
		{
			name: "invalid host - hostname too long",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "a." + string(make([]byte, 254)), // Create hostname > 253 chars
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host",
		},
		{
			name: "invalid host - label too long",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       string(make([]byte, 64)) + ".com", // Label > 63 chars
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host",
		},
		{
			name: "invalid host - empty label",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn..company.com", // Empty label between dots
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "invalid host: empty label",
		},
		{
			name: "invalid name - whitespace only",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "   ",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "profile name is required",
		},
		{
			name: "invalid name - control character",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work\x00VPN",
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "name contains invalid control character",
		},
		{
			name: "invalid name - too long",
			profile: &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       strings.Repeat("a", 101),
				Host:       "vpn.company.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			},
			wantErr: "name is too long",
		},
		{
			name: "invalid description - control character",
			profile: &Profile{
				ID:          "550e8400-e29b-41d4-a716-446655440000",
				Name:        "Work VPN",
				Description: "My\tVPN",
				Host:        "vpn.company.com",
				Port:        443,
				AuthMethod:  AuthMethodPassword,
				Username:    "john.doe",
			},
			wantErr: "description contains invalid control character",
		},
		{
			name: "invalid description - too long",
			profile: &Profile{
				ID:          "550e8400-e29b-41d4-a716-446655440000",
				Name:        "Work VPN",
				Description: strings.Repeat("a", 501),
				Host:        "vpn.company.com",
				Port:        443,
				AuthMethod:  AuthMethodPassword,
				Username:    "john.doe",
			},
			wantErr: "description is too long",
		},
		{
			name: "valid profile with description",
			profile: &Profile{
				ID:          "550e8400-e29b-41d4-a716-446655440000",
				Name:        "Work VPN",
				Description: "My work VPN connection",
				Host:        "vpn.company.com",
				Port:        443,
				AuthMethod:  AuthMethodPassword,
				Username:    "john.doe",
			},
			wantErr: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.profile.Validate()
			if tt.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			}
		})
	}
}

// TestProfile_Validate_HostRejectsShellMetacharacters pins down that the
// RFC 1123 allowlist rejects every shell metacharacter the former
// dangerousChars blacklist covered, so removing the blacklist cannot
// silently weaken host validation in a future refactor.
func TestProfile_Validate_HostRejectsShellMetacharacters(t *testing.T) {
	for _, char := range []string{";", "|", "&", "$", "`", "(", ")", "{", "}", "[", "]", "<", ">", `\`, "'", `"`, " "} {
		t.Run(fmt.Sprintf("rejects %q", char), func(t *testing.T) {
			p := &Profile{
				ID:         "550e8400-e29b-41d4-a716-446655440000",
				Name:       "Work VPN",
				Host:       "vpn" + char + "evil.com",
				Port:       443,
				AuthMethod: AuthMethodPassword,
				Username:   "john.doe",
			}

			err := p.Validate()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid host: invalid character")
		})
	}
}

func TestValidAuthMethods(t *testing.T) {
	methods := ValidAuthMethods()

	assert.Len(t, methods, 4)
	assert.Contains(t, methods, AuthMethodPassword)
	assert.Contains(t, methods, AuthMethodOTP)
	assert.Contains(t, methods, AuthMethodCertificate)
	assert.Contains(t, methods, AuthMethodSAML)
}

func TestAuthMethod_NeedsPassword(t *testing.T) {
	tests := []struct {
		method AuthMethod
		want   bool
	}{
		{AuthMethodPassword, true},
		{AuthMethodOTP, true},
		{AuthMethodCertificate, false},
		{AuthMethodSAML, false},
		{AuthMethod("unknown"), false},
	}

	for _, tt := range tests {
		t.Run(string(tt.method), func(t *testing.T) {
			assert.Equal(t, tt.want, tt.method.NeedsPassword())
		})
	}
}

// TestValidate_TextFieldsRejectControlCharacters asserts every free-text field
// that reaches openfortivpn's argument vector is screened, not just the ones
// rendered in the profile list.
func TestValidate_TextFieldsRejectControlCharacters(t *testing.T) {
	tests := []struct {
		field  string
		mutate func(p *Profile)
	}{
		{"username", func(p *Profile) { p.Username = "user\x00name" }},
		{"realm", func(p *Profile) { p.Realm = "corp\nrealm" }},
		{"trusted certificate", func(p *Profile) { p.TrustedCert = "abc\x07def" }},
	}

	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			p := NewProfile("Valid")
			p.Host = "vpn.example.com"
			p.Username = "user"
			tt.mutate(p)

			err := p.Validate()

			require.Error(t, err, "%s must be screened for control characters", tt.field)
			assert.Contains(t, err.Error(), tt.field)
		})
	}
}

func TestValidate_TextFieldsRejectOverlongValues(t *testing.T) {
	tests := []struct {
		field  string
		mutate func(p *Profile)
	}{
		{"username", func(p *Profile) { p.Username = strings.Repeat("u", maxUsernameLength+1) }},
		{"realm", func(p *Profile) { p.Realm = strings.Repeat("r", maxRealmLength+1) }},
		{"trusted certificate", func(p *Profile) {
			p.TrustedCert = strings.Repeat("a", maxTrustedCertLength+1)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			p := NewProfile("Valid")
			p.Host = "vpn.example.com"
			p.Username = "user"
			tt.mutate(p)

			err := p.Validate()

			require.Error(t, err, "%s must be length-limited", tt.field)
			assert.Contains(t, err.Error(), tt.field)
		})
	}
}

// colonSeparatedFingerprint returns a SHA-256 fingerprint in the colon-separated
// form `openssl x509 -fingerprint` prints, which a user may paste verbatim.
func colonSeparatedFingerprint() string {
	pairs := make([]string, 32)
	for i := range pairs {
		pairs[i] = "AB"
	}
	return strings.Join(pairs, ":")
}

// TestValidate_AcceptsRealisticTextFields guards against the length caps being
// tightened to values that reject ordinary profiles. The rejection tests are
// written relative to the constants, so they stay green for any cap; these
// concrete shapes are what actually pins the caps to something usable.
func TestValidate_AcceptsRealisticTextFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *Profile)
	}{
		{"UPN username", func(p *Profile) { p.Username = "first.last@corp.example.com" }},
		{"down-level AD username", func(p *Profile) { p.Username = `CORP\first.last` }},
		{"long username in a deep domain", func(p *Profile) {
			p.Username = strings.Repeat("a", 40) + "@" + strings.Repeat("sub.", 8) + "corp.example.com"
		}},
		{"hyphenated realm", func(p *Profile) { p.Realm = "corporate-users" }},
		{"dotted realm", func(p *Profile) { p.Realm = "corp.remote-access" }},
		{"sha256 digest", func(p *Profile) { p.TrustedCert = strings.Repeat("ab", 32) }},
		{"colon-separated fingerprint", func(p *Profile) {
			fp := colonSeparatedFingerprint()
			require.Len(t, fp, 95, "openssl prints 32 hex pairs joined by colons")
			p.TrustedCert = fp
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewProfile("Work VPN")
			p.Host = "vpn.example.com"
			p.Username = "user"
			tt.mutate(p)

			assert.NoError(t, p.Validate())
		})
	}
}

// TestValidate_AcceptsValuesAtLengthCap pins the boundary as inclusive, so
// turning the length check into a >= comparison fails here instead of silently
// rejecting values that were previously accepted.
func TestValidate_AcceptsValuesAtLengthCap(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(p *Profile)
	}{
		{"name", func(p *Profile) { p.Name = strings.Repeat("a", maxNameLength) }},
		{"description", func(p *Profile) { p.Description = strings.Repeat("a", maxDescriptionLength) }},
		{"username", func(p *Profile) { p.Username = strings.Repeat("a", maxUsernameLength) }},
		{"realm", func(p *Profile) { p.Realm = strings.Repeat("a", maxRealmLength) }},
		{"trusted certificate", func(p *Profile) {
			p.TrustedCert = strings.Repeat("a", maxTrustedCertLength)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewProfile("Work VPN")
			p.Host = "vpn.example.com"
			p.Username = "user"
			tt.mutate(p)

			assert.NoError(t, p.Validate(), "a value of exactly the cap must be accepted")
		})
	}
}

// Limits are stated in characters, so accented and non-Latin text gets as many.
func TestProfile_Validate_CountsCharacters(t *testing.T) {
	p := NewProfile(strings.Repeat("ā", maxNameLength))
	p.Host, p.Username = "vpn.example.com", "user"
	assert.NoError(t, p.Validate())

	p.Name += "ā"
	assert.ErrorContains(t, p.Validate(), "name is too long")
}
