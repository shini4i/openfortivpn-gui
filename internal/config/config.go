// Package config manages application-level configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/shini4i/openfortivpn-gui/internal/fileutil"
)

const (
	// AppName is the application identifier used for XDG paths.
	AppName = "openfortivpn-gui"
	// ConfigFileName is the name of the main configuration file.
	ConfigFileName = "config.json"
	// ProfilesDirName is the name of the directory containing profile files.
	ProfilesDirName = "profiles"
)

// Config represents the application configuration.
type Config struct {
	DefaultProfileID      string `json:"default_profile_id,omitempty"`
	ReconnectDelaySeconds int    `json:"reconnect_delay_seconds"`
	MaxReconnectAttempts  int    `json:"max_reconnect_attempts"`
	ShowNotifications     bool   `json:"show_notifications"`
	AutoConnect           bool   `json:"auto_connect"`
	OpenFortiVPNPath      string `json:"openfortivpn_path"`
}

// DefaultConfig returns a configuration with sensible defaults.
func DefaultConfig() *Config {
	return &Config{
		ReconnectDelaySeconds: 5,
		MaxReconnectAttempts:  3,
		ShowNotifications:     true,
		AutoConnect:           false,
		OpenFortiVPNPath:      "/usr/bin/openfortivpn",
	}
}

// Paths holds the resolved configuration directories.
type Paths struct {
	ConfigDir   string
	ProfilesDir string
	ConfigFile  string
}

// GetPaths returns the configuration paths following XDG Base Directory spec.
func GetPaths() (*Paths, error) {
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get home directory: %w", err)
		}
		configHome = filepath.Join(homeDir, ".config")
	}

	configDir := filepath.Join(configHome, AppName)
	return &Paths{
		ConfigDir:   configDir,
		ProfilesDir: filepath.Join(configDir, ProfilesDirName),
		ConfigFile:  filepath.Join(configDir, ConfigFileName),
	}, nil
}

// EnsurePaths creates all necessary configuration directories.
func (p *Paths) EnsurePaths() error {
	if err := os.MkdirAll(p.ConfigDir, 0700); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	if err := os.MkdirAll(p.ProfilesDir, 0700); err != nil {
		return fmt.Errorf("failed to create profiles directory: %w", err)
	}
	return nil
}

// errMalformed is returned by Load for a file that is not a valid configuration.
var errMalformed = errors.New("malformed config file")

// Load reads the configuration from disk.
func Load(path string) (*Config, error) {
	// #nosec G304 -- path is from GetPaths() using XDG config directory
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	cfg := DefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("%w: %w", errMalformed, err)
	}

	if problems := cfg.resetInvalidFields(); len(problems) > 0 {
		slog.Warn("Replaced invalid config values with defaults", "path", path, "problems", problems)
	}

	return cfg, nil
}

// Save writes the configuration to disk using atomic write (write to temp, then rename).
func Save(path string, cfg *Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := fileutil.AtomicWrite(path, data, 0600); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	return nil
}

// fieldRules lists every rule Validate enforces. Load uses the same list to
// replace a hand-edited invalid value with its default, so the two cannot drift.
var fieldRules = []struct {
	invalid func(c *Config) bool
	reset   func(c, defaults *Config)
	message string
}{
	{
		invalid: func(c *Config) bool { return c.ReconnectDelaySeconds < 0 },
		reset:   func(c, d *Config) { c.ReconnectDelaySeconds = d.ReconnectDelaySeconds },
		message: "reconnect delay must be non-negative",
	},
	{
		invalid: func(c *Config) bool { return c.MaxReconnectAttempts < 0 },
		reset:   func(c, d *Config) { c.MaxReconnectAttempts = d.MaxReconnectAttempts },
		message: "max reconnect attempts must be non-negative",
	},
	{
		// Resolution happens once at startup in app.go, which falls back to a
		// PATH lookup and only warns when the binary cannot be found at all.
		invalid: func(c *Config) bool { return c.OpenFortiVPNPath == "" },
		reset:   func(c, d *Config) { c.OpenFortiVPNPath = d.OpenFortiVPNPath },
		message: "openfortivpn path must not be empty",
	},
}

// Validate checks if the configuration is valid, returning the first rule it
// breaks.
func (c *Config) Validate() error {
	for _, rule := range fieldRules {
		if rule.invalid(c) {
			return errors.New(rule.message)
		}
	}
	return nil
}

// resetInvalidFields replaces every value Validate would reject with its
// default and returns the rules that were broken. Without it, one bad value
// in a hand-edited file makes every later UpdateField fail validation.
func (c *Config) resetInvalidFields() []string {
	defaults := DefaultConfig()
	var problems []string
	for _, rule := range fieldRules {
		if rule.invalid(c) {
			rule.reset(c, defaults)
			problems = append(problems, rule.message)
		}
	}
	return problems
}

// Manager provides high-level configuration management.
// It is safe for concurrent use from multiple goroutines.
type Manager struct {
	paths  *Paths       // Immutable after construction
	config *Config      // Protected by mu
	mu     sync.RWMutex // Protects config only

	malformed bool // The file could not be parsed; immutable after construction
}

// NewManager creates a new configuration manager.
// It ensures all necessary directories exist and loads the configuration. For a
// malformed file it uses the defaults and leaves the file alone, because this also
// runs in a second launch that only activates the running app.
func NewManager() (*Manager, error) {
	paths, err := GetPaths()
	if err != nil {
		return nil, fmt.Errorf("failed to get config paths: %w", err)
	}

	if err := paths.EnsurePaths(); err != nil {
		return nil, fmt.Errorf("failed to create config directories: %w", err)
	}

	cfg, err := Load(paths.ConfigFile)
	malformed := errors.Is(err, errMalformed)
	if malformed {
		slog.Warn("Using default settings", "error", err)
		cfg = DefaultConfig()
	} else if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}

	return &Manager{
		paths:     paths,
		config:    cfg,
		malformed: malformed,
	}, nil
}

// GetConfig returns a copy of the current configuration.
// The returned copy is safe to read without holding locks.
func (m *Manager) GetConfig() *Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	// Return a copy to prevent race conditions on the config fields
	cfg := *m.config
	return &cfg
}

// SetAsideMalformedFile renames a config file NewManager could not parse, so that
// saving does not overwrite it. Files renamed earlier are kept. It returns the new
// path, or an empty string when the file was fine. Call it once, before any save.
func (m *Manager) SetAsideMalformedFile() (string, error) {
	if !m.malformed {
		return "", nil
	}
	// Reserves an unused name for the rename to replace.
	reserved, err := os.CreateTemp(m.paths.ConfigDir, filepath.Base(m.paths.ConfigFile)+".invalid-*")
	if err != nil {
		return "", fmt.Errorf("failed to set aside malformed config: %w", err)
	}
	_ = reserved.Close()
	if err := os.Rename(m.paths.ConfigFile, reserved.Name()); err != nil {
		_ = os.Remove(reserved.Name())
		return "", fmt.Errorf("failed to set aside malformed config: %w", err)
	}
	return reserved.Name(), nil
}

// GetProfilesPath returns the path to the profiles directory.
func (m *Manager) GetProfilesPath() string {
	return m.paths.ProfilesDir
}

// GetConfigDir returns the path to the configuration directory.
func (m *Manager) GetConfigDir() string {
	return m.paths.ConfigDir
}

// SaveConfig saves the current configuration to disk.
func (m *Manager) SaveConfig() error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return Save(m.paths.ConfigFile, m.config)
}

// UpdateConfig updates the configuration with a new value and saves it.
func (m *Manager) UpdateConfig(cfg *Config) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := cfg.Validate(); err != nil {
		return err
	}
	m.config = cfg
	// Save directly without calling SaveConfig to avoid lock reentry
	return Save(m.paths.ConfigFile, m.config)
}

// UpdateField atomically updates a single config field using a mutator function.
// This avoids read-modify-write race conditions by holding the lock during the entire operation.
// If validation fails, the original config is preserved.
func (m *Manager) UpdateField(mutator func(cfg *Config)) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Create a copy to apply mutation and validate before committing
	configCopy := *m.config
	mutator(&configCopy)
	if err := configCopy.Validate(); err != nil {
		return err
	}

	// Validation passed, apply the change
	*m.config = configCopy
	return Save(m.paths.ConfigFile, m.config)
}
