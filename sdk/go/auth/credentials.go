// Package auth resolves and persists CLI/SDK credentials for the minerva Go
// SDK (docs/design/cli-sdk-design.md 4 章): Device Authorization Grant for
// interactive User login (ADR-0018), Client Credentials for ServiceAccounts,
// and the on-disk cache that lets a `minerva auth login`-ed developer's
// SDK-based scripts reuse the same credentials.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Credentials holds one profile's persisted OAuth2 tokens (design doc 4.2
// 章). AccessToken/Expiry are cached only to avoid a redundant refresh on
// every CLI invocation; RefreshToken is the actual long-lived secret for a
// User login. ServiceAccountClientID/ServiceAccountClientSecret are set
// instead, by `minerva auth login --service-account-key=<file>`, for a
// ServiceAccount login - the two shapes are mutually exclusive within one
// profile.
type Credentials struct {
	RefreshToken string    `json:"refresh_token,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	Expiry       time.Time `json:"expiry"`

	ServiceAccountClientID     string `json:"service_account_client_id,omitempty"`
	ServiceAccountClientSecret string `json:"service_account_client_secret,omitempty"`
}

// Store persists Credentials keyed by profile name in a single JSON file
// (design doc 4.2 章). The zero value is not usable; Path must be set
// (DefaultCredentialsPath for production use, or a temp file in tests).
type Store struct {
	Path string
}

// DefaultCredentialsPath returns
// "$XDG_CONFIG_HOME/minerva/credentials.json" (os.UserConfigDir()-based,
// design doc 4.2 章): "~/.config/minerva/credentials.json" on Linux.
func DefaultCredentialsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("auth: resolve user config dir: %w", err)
	}
	return filepath.Join(dir, "minerva", "credentials.json"), nil
}

// Load reads profile's Credentials, returning an error if the file or the
// profile entry within it does not exist.
func (s *Store) Load(profile string) (Credentials, error) {
	all, err := s.readAll()
	if err != nil {
		return Credentials{}, err
	}
	creds, ok := all[profile]
	if !ok {
		return Credentials{}, fmt.Errorf("auth: no saved credentials for profile %q", profile)
	}
	return creds, nil
}

// Save writes creds under profile, creating the file (mode 0600, design doc
// 4.2 章) if it does not exist yet and preserving every other profile
// already stored in it.
func (s *Store) Save(profile string, creds Credentials) error {
	return s.locked(context.Background(), func() error { return s.save(profile, creds) })
}

// locked runs fn while no other process, of any minerva SDK or CLI, reads the file to change it.
func (s *Store) locked(ctx context.Context, fn func() error) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("auth: create credentials directory: %w", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, lockWaitTimeout)
	defer cancel()
	release, err := fileLock{path: s.Path + lockSuffix, stale: lockStale}.acquire(waitCtx)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// save is Save for a caller that holds the lock.
func (s *Store) save(profile string, creds Credentials) error {
	all, err := s.readAll()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if all == nil {
		all = map[string]Credentials{}
	}
	all[profile] = creds
	return s.writeAll(all)
}

// Delete removes profile's entry, leaving every other profile untouched.
func (s *Store) Delete(profile string) error {
	return s.locked(context.Background(), func() error {
		all, err := s.readAll()
		if err != nil {
			return err
		}
		delete(all, profile)
		return s.writeAll(all)
	})
}

func (s *Store) readAll() (map[string]Credentials, error) {
	var data []byte
	err := retryWhileOpen(func() (err error) {
		data, err = os.ReadFile(s.Path)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("auth: read credentials file %q: %w", s.Path, err)
	}
	var all map[string]Credentials
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("auth: parse credentials file %q: %w", s.Path, err)
	}
	return all, nil
}

// writeAll replaces the file in one step: readers do not take the lock, and must never see half of it.
func (s *Store) writeAll(all map[string]Credentials) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("auth: marshal credentials: %w", err)
	}
	// CreateTemp makes the file 0600.
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), filepath.Base(s.Path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("auth: write credentials file %q: %w", s.Path, err)
	}
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = retryWhileOpen(func() error { return os.Rename(tmp.Name(), s.Path) })
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("auth: write credentials file %q: %w", s.Path, err)
	}
	return nil
}
