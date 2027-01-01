package hydralogin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
)

// defaultProviderCacheTTL bounds how long another IAM Admin replica can keep
// serving a provider that an Operator just disabled. The replica that handled
// the change calls Invalidate for an immediate effect.
const defaultProviderCacheTTL = 30 * time.Second

// ProviderStore reads identity_providers rows. Implemented in production by
// (*repo.IdentityProviderRepository).
type ProviderStore interface {
	List(ctx context.Context) ([]repo.IdentityProvider, error)
}

// DBProviderRegistry is the ProviderRegistry backed by identity_providers
// (ADR-0120 Decision 2). It builds each enabled row into a Provider, resolving
// the client secret from its reference (source=config) or by decrypting it
// (source=api), and caches the result.
type DBProviderRegistry struct {
	Store   ProviderStore
	Secrets *secretref.Resolver
	// Keys decrypts api-sourced secrets. May be nil only if no such row exists.
	Keys *secretbox.Keyring
	// RedirectURL is IAM Admin's login callback URL registered with every IdP.
	RedirectURL string
	// AllowInsecure permits http issuers/base URLs (development and tests only).
	AllowInsecure bool
	CacheTTL      time.Duration
	Logger        *slog.Logger
	Now           func() time.Time

	mu       sync.Mutex
	loadedAt time.Time
	entries  map[string]registryEntry
}

type registryEntry struct {
	info      ProviderInfo
	provider  Provider
	updatedAt time.Time
	secret    string
}

func (r *DBProviderRegistry) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *DBProviderRegistry) ttl() time.Duration {
	if r.CacheTTL > 0 {
		return r.CacheTTL
	}
	return defaultProviderCacheTTL
}

func (r *DBProviderRegistry) logger() *slog.Logger {
	if r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}

// Invalidate drops the cache so the next lookup re-reads the database.
func (r *DBProviderRegistry) Invalidate() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadedAt = time.Time{}
}

// Validate loads every enabled provider and fails if any cannot be built
// (unresolvable secret reference, bad issuer, undecryptable secret). Called at
// startup so a misconfiguration stops the process instead of surfacing as a
// broken login button later.
func (r *DBProviderRegistry) Validate(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, errs, err := r.build(ctx)
	if err != nil {
		return err
	}
	return errors.Join(errs...)
}

// Provider implements ProviderRegistry.
func (r *DBProviderRegistry) Provider(ctx context.Context, id string) (Provider, error) {
	entries, err := r.current(ctx)
	if err != nil {
		return nil, err
	}
	e, ok := entries[id]
	if !ok {
		return nil, ErrProviderNotFound
	}
	return e.provider, nil
}

// Enabled implements ProviderRegistry.
func (r *DBProviderRegistry) Enabled(ctx context.Context) ([]ProviderInfo, error) {
	entries, err := r.current(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProviderInfo, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *DBProviderRegistry) current(ctx context.Context) (map[string]registryEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries != nil && r.now().Sub(r.loadedAt) < r.ttl() {
		return r.entries, nil
	}
	entries, errs, err := r.build(ctx)
	if err != nil {
		// Keep serving the previous set rather than locking everyone out
		// because the database blipped.
		if r.entries != nil {
			r.logger().ErrorContext(ctx, "hydralogin: reload login providers failed; serving cached set", "error", err)
			return r.entries, nil
		}
		return nil, err
	}
	for _, e := range errs {
		r.logger().ErrorContext(ctx, "hydralogin: login provider unavailable", "error", e)
	}
	return entries, nil
}

// build reads the table and builds every enabled row, installing the result as
// the cache. Per-row failures are returned in errs; the rest still work.
func (r *DBProviderRegistry) build(ctx context.Context) (entries map[string]registryEntry, errs []error, err error) {
	rows, err := r.Store.List(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("hydralogin: list identity providers: %w", err)
	}
	entries = make(map[string]registryEntry, len(rows))
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		secret, err := r.secretFor(ctx, row)
		if err != nil {
			errs = append(errs, fmt.Errorf("provider %q: %w", row.ID, err))
			continue
		}
		if prev, ok := r.entries[row.ID]; ok && prev.updatedAt.Equal(row.UpdatedAt) && prev.secret == secret {
			entries[row.ID] = prev
			continue
		}
		p, err := r.newProvider(row, secret)
		if err != nil {
			errs = append(errs, fmt.Errorf("provider %q: %w", row.ID, err))
			continue
		}
		entries[row.ID] = registryEntry{
			info:     ProviderInfo{ID: row.ID, Type: row.Type, DisplayName: row.DisplayName},
			provider: p, updatedAt: row.UpdatedAt, secret: secret,
		}
	}
	for id, old := range r.entries {
		if cur, ok := entries[id]; !ok || cur.provider != old.provider {
			closeProvider(old.provider)
		}
	}
	r.entries, r.loadedAt = entries, r.now()
	return entries, errs, nil
}

func closeProvider(p Provider) {
	if c, ok := p.(interface{ Close() }); ok {
		c.Close()
	}
}

func (r *DBProviderRegistry) secretFor(ctx context.Context, row repo.IdentityProvider) (string, error) {
	if row.Source == repo.IdentityProviderSourceConfig {
		return r.Secrets.Resolve(ctx, row.SecretRef)
	}
	if r.Keys == nil {
		return "", errors.New("no encryption key is configured to decrypt the client secret")
	}
	pt, err := r.Keys.Open(secretbox.Sealed{Ciphertext: row.SecretCiphertext, Nonce: row.SecretNonce, KeyID: row.SecretKeyID}, repo.IdentityProviderSecretAAD(row.ID))
	if err != nil {
		return "", fmt.Errorf("decrypt client secret: %w", err)
	}
	return string(pt), nil
}

func (r *DBProviderRegistry) newProvider(row repo.IdentityProvider, secret string) (Provider, error) {
	switch row.Type {
	case repo.IdentityProviderTypeOIDC:
		return NewOIDCProvider(OIDCConfig{
			Issuer: row.Issuer, ClientID: row.ClientID, ClientSecret: secret,
			RedirectURL: r.RedirectURL, Scopes: row.Scopes, AllowInsecure: r.AllowInsecure,
		})
	case repo.IdentityProviderTypeGitHub:
		return NewGitHubProvider(GitHubConfig{
			ClientID: row.ClientID, ClientSecret: secret, RedirectURL: r.RedirectURL,
			BaseURL: row.BaseURL, AllowInsecure: r.AllowInsecure,
		})
	}
	return nil, fmt.Errorf("unknown provider type %q", row.Type)
}
