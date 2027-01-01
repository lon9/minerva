package hydralogin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/safehttp"
)

var providerIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// ConfigProvider is one entry of IAM_ADMIN_LOGIN_PROVIDERS (ADR-0120
// Decision 2). The client secret is only ever a reference (client_secret_ref,
// e.g. env:NAME or file:/path); a literal client_secret key is rejected.
type ConfigProvider struct {
	ID              string   `json:"id"`
	Type            string   `json:"type"`
	DisplayName     string   `json:"display_name"`
	Issuer          string   `json:"issuer"`
	BaseURL         string   `json:"base_url"`
	ClientID        string   `json:"client_id"`
	ClientSecretRef string   `json:"client_secret_ref"`
	Scopes          []string `json:"scopes"`
}

// ParseConfigProviders decodes and validates the JSON array of
// IAM_ADMIN_LOGIN_PROVIDERS. An empty string yields no providers.
func ParseConfigProviders(raw string, allowInsecure bool) ([]ConfigProvider, error) {
	if raw == "" {
		return nil, nil
	}
	// A secret pasted in place of a reference must fail loudly, and the error
	// must not echo it, so the check runs on the key set before decoding.
	var generic []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &generic); err != nil {
		return nil, errors.New("hydralogin: login providers must be a JSON array of objects")
	}
	for i, entry := range generic {
		if _, bad := entry["client_secret"]; bad {
			return nil, fmt.Errorf("hydralogin: login provider #%d: client_secret must not be set in config; use client_secret_ref (env:NAME or file:/path)", i)
		}
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	var providers []ConfigProvider
	if err := dec.Decode(&providers); err != nil {
		return nil, fmt.Errorf("hydralogin: login providers: %w", err)
	}
	seen := map[string]bool{}
	for i, p := range providers {
		if err := p.validate(allowInsecure); err != nil {
			return nil, fmt.Errorf("hydralogin: login provider #%d (%q): %w", i, p.ID, err)
		}
		if seen[p.ID] {
			return nil, fmt.Errorf("hydralogin: duplicate login provider id %q", p.ID)
		}
		seen[p.ID] = true
	}
	return providers, nil
}

func (p ConfigProvider) validate(allowInsecure bool) error {
	err := ValidateProvider(repo.IdentityProvider{
		ID: p.ID, Type: p.Type, DisplayName: p.DisplayName, Issuer: p.Issuer, BaseURL: p.BaseURL, ClientID: p.ClientID,
	}, allowInsecure)
	if err != nil {
		return err
	}
	if p.ClientSecretRef == "" {
		return errors.New("client_secret_ref is required")
	}
	return nil
}

// ValidateProvider checks the fields shared by every way of defining a login
// provider (the config seed and the Operator API): id format, required names,
// and the type-specific issuer/base_url rules including the https and
// no-credentials URL checks. It says nothing about the secret.
func ValidateProvider(p repo.IdentityProvider, allowInsecure bool) error {
	if !providerIDPattern.MatchString(p.ID) {
		return errors.New("id must match [a-z][a-z0-9-]{0,62}")
	}
	if p.DisplayName == "" || p.ClientID == "" {
		return errors.New("display_name and client_id are required")
	}
	switch p.Type {
	case repo.IdentityProviderTypeOIDC:
		if p.BaseURL != "" {
			return errors.New("base_url is only valid for type github")
		}
		if _, err := safehttp.CheckURL(p.Issuer, allowInsecure); err != nil {
			return fmt.Errorf("issuer: %w", err)
		}
	case repo.IdentityProviderTypeGitHub:
		if p.Issuer != "" {
			return errors.New("issuer is only valid for type oidc")
		}
		if p.BaseURL != "" {
			if _, err := safehttp.CheckURL(p.BaseURL, allowInsecure); err != nil {
				return fmt.Errorf("base_url: %w", err)
			}
		}
	default:
		return fmt.Errorf("type must be %q or %q", repo.IdentityProviderTypeOIDC, repo.IdentityProviderTypeGitHub)
	}
	return nil
}

// SeedStore is the part of the repository the startup seed needs.
type SeedStore interface {
	UpsertFromConfig(ctx context.Context, p repo.IdentityProvider) error
	DeleteConfigExcept(ctx context.Context, keep []string) (int64, error)
}

// SeedConfigProviders upserts providers as source=config rows and removes
// config rows that are no longer listed (ADR-0120 Decision 2).
func SeedConfigProviders(ctx context.Context, store SeedStore, providers []ConfigProvider) error {
	ids := make([]string, 0, len(providers))
	for _, p := range providers {
		err := store.UpsertFromConfig(ctx, repo.IdentityProvider{
			ID: p.ID, Type: p.Type, DisplayName: p.DisplayName, Issuer: p.Issuer, BaseURL: p.BaseURL,
			ClientID: p.ClientID, Scopes: p.Scopes, SecretRef: p.ClientSecretRef,
		})
		if err != nil {
			return fmt.Errorf("hydralogin: seed login provider %q: %w", p.ID, err)
		}
		ids = append(ids, p.ID)
	}
	sort.Strings(ids)
	if _, err := store.DeleteConfigExcept(ctx, ids); err != nil {
		return fmt.Errorf("hydralogin: prune login providers: %w", err)
	}
	return nil
}
