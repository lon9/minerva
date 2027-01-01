package admin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// maxIdentityProviderSecretBytes bounds an IdP client secret. Real secrets are
// well under 1 KiB; the bound only stops a caller from storing arbitrary blobs.
const maxIdentityProviderSecretBytes = 4096

var (
	// ErrInvalidIdentityProvider wraps a rejected provider definition. Its text
	// names the offending field and never includes the client secret.
	ErrInvalidIdentityProvider = errors.New("admin: invalid identity provider")

	// ErrLastIdentityProvider is returned when disabling or deleting a provider
	// would leave no enabled login provider (ADR-0120 Decision 2).
	ErrLastIdentityProvider = errors.New("admin: cannot disable or delete the last enabled identity provider")
)

// identityProviderStore is the subset of *repo.IdentityProviderRepository
// IdentityProviderService needs.
type identityProviderStore interface {
	Create(ctx context.Context, p repo.IdentityProvider) error
	Get(ctx context.Context, id string) (repo.IdentityProvider, error)
	List(ctx context.Context) ([]repo.IdentityProvider, error)
	Update(ctx context.Context, p repo.IdentityProvider) error
	SetEnabled(ctx context.Context, id string, enabled bool) error
	Delete(ctx context.Context, id string) error
}

// IdentityProviderInput is a login provider definition from the Operator API.
// ClientSecret is write-only: it is encrypted on the way in and never returned.
type IdentityProviderInput struct {
	ID           string
	Type         string
	DisplayName  string
	Issuer       string
	BaseURL      string
	ClientID     string
	ClientSecret string
	Scopes       []string
	Enabled      bool
	// ReadAt is the UpdatedAt the caller's change is based on. Update writes
	// only if the row still has it.
	ReadAt time.Time
}

// IdentityProviderService implements the Operator-managed (source=api) side of
// the login IdP registry (ADR-0120): validation, envelope encryption of the
// client secret, the "never lose the last login method" floor, and cache
// invalidation so a change takes effect on this replica immediately.
type IdentityProviderService struct {
	store         identityProviderStore
	keys          *secretbox.Keyring
	invalidate    func()
	allowInsecure bool
}

// NewIdentityProviderService wires the service. invalidate is called after each
// successful change (typically DBProviderRegistry.Invalidate) and may be nil.
func NewIdentityProviderService(store identityProviderStore, keys *secretbox.Keyring, invalidate func()) *IdentityProviderService {
	return &IdentityProviderService{store: store, keys: keys, invalidate: invalidate}
}

// WithInsecureIdPURLs permits http issuers/base URLs (development and tests
// only, mirroring IAM_ADMIN_LOGIN_ALLOW_INSECURE_IDP).
func (s *IdentityProviderService) WithInsecureIdPURLs(allow bool) *IdentityProviderService {
	s.allowInsecure = allow
	return s
}

func (s *IdentityProviderService) changed() {
	if s.invalidate != nil {
		s.invalidate()
	}
}

// Create registers an api-sourced provider.
func (s *IdentityProviderService) Create(ctx context.Context, in IdentityProviderInput) (repo.IdentityProvider, error) {
	p := repo.IdentityProvider{
		ID: in.ID, Type: in.Type, DisplayName: in.DisplayName, Issuer: in.Issuer, BaseURL: in.BaseURL,
		ClientID: in.ClientID, Scopes: in.Scopes, Enabled: in.Enabled,
	}
	if err := hydralogin.ValidateProvider(p, s.allowInsecure); err != nil {
		return repo.IdentityProvider{}, fmt.Errorf("%w: %v", ErrInvalidIdentityProvider, err)
	}
	if in.ClientSecret == "" {
		return repo.IdentityProvider{}, fmt.Errorf("%w: client_secret is required", ErrInvalidIdentityProvider)
	}
	if err := s.sealInto(&p, in.ClientSecret); err != nil {
		return repo.IdentityProvider{}, err
	}
	if err := s.store.Create(ctx, p); err != nil {
		return repo.IdentityProvider{}, err
	}
	s.changed()
	return s.store.Get(ctx, p.ID)
}

// Get returns one provider (never its secret).
func (s *IdentityProviderService) Get(ctx context.Context, id string) (repo.IdentityProvider, error) {
	return s.store.Get(ctx, id)
}

// Update rewrites an api-sourced provider. The type is fixed at creation. An
// empty ClientSecret keeps the stored secret.
func (s *IdentityProviderService) Update(ctx context.Context, in IdentityProviderInput) (repo.IdentityProvider, error) {
	cur, err := s.store.Get(ctx, in.ID)
	if err != nil {
		return repo.IdentityProvider{}, err
	}
	if cur.Source == repo.IdentityProviderSourceConfig {
		return repo.IdentityProvider{}, repo.ErrIdentityProviderFromConfig
	}
	p := repo.IdentityProvider{
		ID: in.ID, Type: cur.Type, DisplayName: in.DisplayName, Issuer: in.Issuer, BaseURL: in.BaseURL,
		ClientID: in.ClientID, Scopes: in.Scopes, UpdatedAt: in.ReadAt,
	}
	if err := hydralogin.ValidateProvider(p, s.allowInsecure); err != nil {
		return repo.IdentityProvider{}, fmt.Errorf("%w: %v", ErrInvalidIdentityProvider, err)
	}
	if in.ClientSecret != "" {
		if err := s.sealInto(&p, in.ClientSecret); err != nil {
			return repo.IdentityProvider{}, err
		}
	}
	if err := s.store.Update(ctx, p); err != nil {
		return repo.IdentityProvider{}, err
	}
	s.changed()
	return s.store.Get(ctx, p.ID)
}

// SetEnabled enables or disables any provider, config-sourced included.
// Disabling the last enabled provider is refused.
//
// The last-provider check and the write are not one transaction. Operator-driven
// edits are rare and a lost race could at worst leave zero enabled providers,
// which the next startup seed or an Operator re-enable repairs.
func (s *IdentityProviderService) SetEnabled(ctx context.Context, id string, enabled bool) (repo.IdentityProvider, error) {
	cur, err := s.store.Get(ctx, id)
	if err != nil {
		return repo.IdentityProvider{}, err
	}
	if !enabled && cur.Enabled {
		if err := s.requireAnotherEnabled(ctx, id); err != nil {
			return repo.IdentityProvider{}, err
		}
	}
	if err := s.store.SetEnabled(ctx, id, enabled); err != nil {
		return repo.IdentityProvider{}, err
	}
	s.changed()
	return s.store.Get(ctx, id)
}

// Delete removes an api-sourced provider. Deleting the last enabled provider is
// refused.
func (s *IdentityProviderService) Delete(ctx context.Context, id string) error {
	cur, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if cur.Source == repo.IdentityProviderSourceConfig {
		return repo.ErrIdentityProviderFromConfig
	}
	if cur.Enabled {
		if err := s.requireAnotherEnabled(ctx, id); err != nil {
			return err
		}
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	s.changed()
	return nil
}

// List returns every provider.
func (s *IdentityProviderService) List(ctx context.Context) ([]repo.IdentityProvider, error) {
	return s.store.List(ctx)
}

func (s *IdentityProviderService) requireAnotherEnabled(ctx context.Context, id string) error {
	all, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range all {
		if p.ID != id && p.Enabled {
			return nil
		}
	}
	return ErrLastIdentityProvider
}

func (s *IdentityProviderService) sealInto(p *repo.IdentityProvider, secret string) error {
	if len(secret) > maxIdentityProviderSecretBytes {
		return fmt.Errorf("%w: client_secret is too long", ErrInvalidIdentityProvider)
	}
	sealed, err := s.keys.Seal([]byte(secret), repo.IdentityProviderSecretAAD(p.ID))
	if err != nil {
		return fmt.Errorf("admin: seal identity provider secret: %w", err)
	}
	p.SecretCiphertext, p.SecretNonce, p.SecretKeyID = sealed.Ciphertext, sealed.Nonce, sealed.KeyID
	return nil
}
