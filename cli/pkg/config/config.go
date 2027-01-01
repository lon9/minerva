// Package config manages the minerva CLI's named endpoint profiles
// (docs/design/cli-sdk-design.md 5 章): the non-secret config.yaml that records
// each profile's Gateway endpoint and OAuth2 client settings, plus which
// profile is the default. Credentials themselves live separately in
// sdk/go/auth's credentials.json (design doc 4.2 章).
//
// It lives under cli/pkg (not cli/internal) solely so cli-operator, a
// separate command tree in this same Go module, can import it
// (docs/design/operator-cli-sdk-design.md 3 章) - not a commitment to
// external/cross-module compatibility.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Profile holds one named profile's connection settings (design doc 5 章).
// It contains no secrets, only the Gateway endpoint and the OAuth2 settings
// needed to drive sdk/go/auth's device flow / token refresh for this
// instance.
type Profile struct {
	// URL is this instance's public URL the profile was created from
	// (`profiles create --url`); the settings below come from it (IMP-46).
	URL      string `yaml:"url,omitempty"`
	Endpoint string `yaml:"endpoint"`
	ClientID string `yaml:"client_id,omitempty"`
	// DeviceAuthURL and TokenURL are Hydra's device authorization (initial
	// login) and token (login, refresh, ServiceAccount login) endpoints.
	DeviceAuthURL string `yaml:"device_auth_url,omitempty"`
	TokenURL      string `yaml:"token_url,omitempty"`
	// Project and Environment are the default scope (a name or an id) that
	// commands use when --project / --environment are omitted.
	Project     string `yaml:"project,omitempty"`
	Environment string `yaml:"environment,omitempty"`
}

// Config is the on-disk shape of config.yaml.
type Config struct {
	DefaultProfile string             `yaml:"default_profile,omitempty"`
	Profiles       map[string]Profile `yaml:"profiles,omitempty"`
}

// Store reads/writes Config at Path (design doc 5 章). The zero value is not
// usable; Path must be set (DefaultConfigPath for production use, or a temp
// file in tests).
type Store struct {
	Path string
}

// DefaultConfigPath returns "$XDG_CONFIG_HOME/minerva/config.yaml"
// (os.UserConfigDir()-based, design doc 5 章):
// "~/.config/minerva/config.yaml" on Linux. Equivalent to
// DefaultConfigPathIn("minerva").
func DefaultConfigPath() (string, error) {
	return DefaultConfigPathIn("minerva")
}

// DefaultConfigPathIn returns "$XDG_CONFIG_HOME/<dirName>/config.yaml"
// (os.UserConfigDir()-based): the escape hatch minerva-operator uses to
// keep its config.yaml in "~/.config/minerva-operator/" instead of the
// tenant CLI's "~/.config/minerva/" (docs/design/operator-cli-sdk-design.md 3 章).
func DefaultConfigPathIn(dirName string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config: resolve user config dir: %w", err)
	}
	return filepath.Join(dir, dirName, "config.yaml"), nil
}

// Load reads Config from Path, returning an error wrapping os.ErrNotExist if
// the file does not exist yet.
func (s *Store) Load() (Config, error) {
	data, err := os.ReadFile(s.Path)
	if err != nil {
		return Config{}, fmt.Errorf("config: read config file %q: %w", s.Path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("config: parse config file %q: %w", s.Path, err)
	}
	return cfg, nil
}

// Save writes cfg to Path, creating its parent directory if necessary.
func (s *Store) Save(cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("config: create config directory: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("config: marshal config: %w", err)
	}
	if err := os.WriteFile(s.Path, data, 0o644); err != nil {
		return fmt.Errorf("config: write config file %q: %w", s.Path, err)
	}
	return nil
}

// CreateProfile adds or replaces the named profile. The first profile ever
// created becomes the default (design doc 5 章's `minerva config profiles
// create` row); later ones leave the existing default untouched.
func (s *Store) CreateProfile(name string, p Profile) error {
	cfg, err := s.Load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if cfg.Profiles == nil {
		cfg.Profiles = map[string]Profile{}
	}
	cfg.Profiles[name] = p
	if cfg.DefaultProfile == "" {
		cfg.DefaultProfile = name
	}
	return s.Save(cfg)
}

// UseProfile sets name as the default profile (`minerva config profiles
// use`), failing if no profile by that name has been created.
func (s *Store) UseProfile(name string) error {
	cfg, err := s.Load()
	if err != nil {
		return err
	}
	if _, ok := cfg.Profiles[name]; !ok {
		return fmt.Errorf("config: no such profile %q", name)
	}
	cfg.DefaultProfile = name
	return s.Save(cfg)
}

// ListProfiles returns the current Config (`minerva config profiles list`),
// treating a missing config file as simply having no profiles yet rather
// than an error.
func (s *Store) ListProfiles() (Config, error) {
	cfg, err := s.Load()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, err
	}
	return cfg, nil
}

// SetScope sets the default Project and/or Environment of the named profile
// (`minerva config profiles set-scope`). A nil argument leaves that value as
// it is; an empty string clears it.
func (s *Store) SetScope(profileName string, project, environment *string) error {
	cfg, err := s.Load()
	if err != nil {
		return err
	}
	p, ok := cfg.Profiles[profileName]
	if !ok {
		return fmt.Errorf("config: no such profile %q", profileName)
	}
	if project != nil {
		p.Project = *project
	}
	if environment != nil {
		p.Environment = *environment
	}
	cfg.Profiles[profileName] = p
	return s.Save(cfg)
}
