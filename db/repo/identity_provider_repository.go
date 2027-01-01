package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

// Identity provider types and sources (migration 000023).
const (
	IdentityProviderTypeOIDC   = "oidc"
	IdentityProviderTypeGitHub = "github"

	IdentityProviderSourceConfig = "config"
	IdentityProviderSourceAPI    = "api"
)

// ErrIdentityProviderIDConflict is returned when a config seed would take over
// the id of a provider registered through the API (or vice versa).
var ErrIdentityProviderIDConflict = errors.New("repo: identity provider id already used by another source")

// ErrIdentityProviderFromConfig is returned when an edit or delete targets a
// source=config row; those are owned by IAM_ADMIN_LOGIN_PROVIDERS.
var ErrIdentityProviderFromConfig = errors.New("repo: identity provider is managed by config")

// IdentityProvider is one identity_providers row (ADR-0120). Exactly one of
// SecretRef (source=config) or the Secret* fields (source=api) is set.
type IdentityProvider struct {
	ID          string
	Type        string
	DisplayName string
	Issuer      string
	BaseURL     string
	ClientID    string
	Scopes      []string
	Enabled     bool
	Source      string

	SecretRef        string
	SecretCiphertext []byte
	SecretNonce      []byte
	SecretKeyID      string

	CreatedAt time.Time
	UpdatedAt time.Time
}

// IdentityProviderRepository persists login IdPs.
type IdentityProviderRepository struct {
	db querier
}

func NewIdentityProviderRepository(db querier) *IdentityProviderRepository {
	return &IdentityProviderRepository{db: db}
}

const identityProviderColumns = `id, type, display_name, issuer, base_url, client_id, scopes, enabled, source,
	secret_ref, secret_ciphertext, secret_nonce, secret_key_id, created_at, updated_at`

func scanIdentityProvider(row pgx.Row) (IdentityProvider, error) {
	var p IdentityProvider
	err := row.Scan(&p.ID, &p.Type, &p.DisplayName, &p.Issuer, &p.BaseURL, &p.ClientID, &p.Scopes, &p.Enabled, &p.Source,
		&p.SecretRef, &p.SecretCiphertext, &p.SecretNonce, &p.SecretKeyID, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// UpsertFromConfig inserts or updates a config-sourced provider (startup seed).
// The enabled flag of an existing row is preserved so an Operator's disabling
// survives restarts. It fails with ErrIdentityProviderIDConflict if the id is
// held by an api-sourced row.
func (r *IdentityProviderRepository) UpsertFromConfig(ctx context.Context, p IdentityProvider) error {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO identity_providers (id, type, display_name, issuer, base_url, client_id, scopes, source, secret_ref)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'config', $8)
		ON CONFLICT (id) DO UPDATE SET
			type = EXCLUDED.type, display_name = EXCLUDED.display_name, issuer = EXCLUDED.issuer,
			base_url = EXCLUDED.base_url, client_id = EXCLUDED.client_id, scopes = EXCLUDED.scopes,
			secret_ref = EXCLUDED.secret_ref, updated_at = now()
		WHERE identity_providers.source = 'config'`,
		p.ID, p.Type, p.DisplayName, p.Issuer, p.BaseURL, p.ClientID, nonNilScopes(p.Scopes), p.SecretRef)
	if err != nil {
		return fmt.Errorf("repo: upsert config identity provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrIdentityProviderIDConflict
	}
	return nil
}

// Create inserts an api-sourced provider whose secret is already encrypted.
func (r *IdentityProviderRepository) Create(ctx context.Context, p IdentityProvider) error {
	_, err := r.db.Exec(ctx, `
		INSERT INTO identity_providers (id, type, display_name, issuer, base_url, client_id, scopes, enabled, source,
			secret_ciphertext, secret_nonce, secret_key_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'api', $9, $10, $11)`,
		p.ID, p.Type, p.DisplayName, p.Issuer, p.BaseURL, p.ClientID, nonNilScopes(p.Scopes), p.Enabled,
		p.SecretCiphertext, p.SecretNonce, p.SecretKeyID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrIdentityProviderIDConflict
	}
	if err != nil {
		return fmt.Errorf("repo: create identity provider: %w", err)
	}
	return nil
}

// Update rewrites an api-sourced provider's editable fields (the type never
// changes). A nil SecretCiphertext keeps the stored secret. It returns
// ErrNotFound if the row is absent, ErrIdentityProviderFromConfig if it is
// config-sourced, and etag.ErrMismatch if it changed since p.UpdatedAt.
func (r *IdentityProviderRepository) Update(ctx context.Context, p IdentityProvider) error {
	tag, err := r.db.Exec(ctx, `
		UPDATE identity_providers SET
			display_name = $2, issuer = $3, base_url = $4, client_id = $5, scopes = $6,
			secret_ciphertext = COALESCE($7::bytea, secret_ciphertext),
			secret_nonce = COALESCE($8::bytea, secret_nonce),
			secret_key_id = CASE WHEN $7::bytea IS NULL THEN secret_key_id ELSE $9 END,
			updated_at = now()
		WHERE id = $1 AND source = 'api' AND updated_at = $10`,
		p.ID, p.DisplayName, p.Issuer, p.BaseURL, p.ClientID, nonNilScopes(p.Scopes),
		p.SecretCiphertext, p.SecretNonce, p.SecretKeyID, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("repo: update identity provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.staleMissingOrConfig(ctx, p.ID)
	}
	return nil
}

// SetEnabled flips the enabled flag of any provider, config-sourced included.
func (r *IdentityProviderRepository) SetEnabled(ctx context.Context, id string, enabled bool) error {
	tag, err := r.db.Exec(ctx, `UPDATE identity_providers SET enabled = $2, updated_at = now() WHERE id = $1`, id, enabled)
	if err != nil {
		return fmt.Errorf("repo: set identity provider enabled: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Delete removes an api-sourced provider.
func (r *IdentityProviderRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM identity_providers WHERE id = $1 AND source = 'api'`, id)
	if err != nil {
		return fmt.Errorf("repo: delete identity provider: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.missingOrConfig(ctx, id)
	}
	return nil
}

// staleMissingOrConfig explains why an update that also compared updated_at
// touched no row.
func (r *IdentityProviderRepository) staleMissingOrConfig(ctx context.Context, id string) error {
	p, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	if p.Source != "api" {
		return ErrIdentityProviderFromConfig
	}
	return etag.ErrMismatch
}

// missingOrConfig explains why an api-only write touched no row.
func (r *IdentityProviderRepository) missingOrConfig(ctx context.Context, id string) error {
	if _, err := r.Get(ctx, id); err != nil {
		return err
	}
	return ErrIdentityProviderFromConfig
}

// IdentityProviderSecretAAD is the secretbox additional authenticated data for
// an identity provider's client secret, so a ciphertext copied to another row
// no longer decrypts.
func IdentityProviderSecretAAD(providerID string) []byte {
	return secretbox.AAD("idp", providerID)
}

// SealedSecret is an encrypted client secret as persisted: ciphertext, nonce
// and the id of the master-key generation that produced it.
type SealedSecret struct {
	Ciphertext []byte
	Nonce      []byte
	KeyID      string
}

// RewrapSecret replaces an api-sourced provider's encrypted secret with next,
// but only if the row still holds old (compared by key id and nonce, which is
// unique per encryption). It reports false, without error, when the row is
// gone, config-sourced or was changed since old was read, so a key rotation
// never overwrites a secret an Operator just replaced.
func (r *IdentityProviderRepository) RewrapSecret(ctx context.Context, id string, old, next SealedSecret) (bool, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE identity_providers SET
			secret_ciphertext = $4, secret_nonce = $5, secret_key_id = $6, updated_at = now()
		WHERE id = $1 AND source = 'api' AND secret_key_id = $2 AND secret_nonce = $3`,
		id, old.KeyID, old.Nonce, next.Ciphertext, next.Nonce, next.KeyID)
	if err != nil {
		return false, fmt.Errorf("repo: rewrap identity provider secret: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// Get returns the provider with id, or ErrNotFound.
func (r *IdentityProviderRepository) Get(ctx context.Context, id string) (IdentityProvider, error) {
	p, err := scanIdentityProvider(r.db.QueryRow(ctx, `SELECT `+identityProviderColumns+` FROM identity_providers WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return IdentityProvider{}, ErrNotFound
	}
	if err != nil {
		return IdentityProvider{}, fmt.Errorf("repo: get identity provider: %w", err)
	}
	return p, nil
}

// List returns all providers ordered by id. The set is small (an Operator
// registers a handful), so it is not paginated.
func (r *IdentityProviderRepository) List(ctx context.Context) ([]IdentityProvider, error) {
	rows, err := r.db.Query(ctx, `SELECT `+identityProviderColumns+` FROM identity_providers ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("repo: list identity providers: %w", err)
	}
	defer rows.Close()
	var out []IdentityProvider
	for rows.Next() {
		p, err := scanIdentityProvider(rows)
		if err != nil {
			return nil, fmt.Errorf("repo: scan identity provider: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: list identity providers: %w", err)
	}
	return out, nil
}

// DeleteConfigExcept removes config-sourced providers whose id is not in keep,
// so an entry dropped from IAM_ADMIN_LOGIN_PROVIDERS stops being offered (and
// its dangling secret reference stops failing startup). api-sourced rows are
// never touched. It returns the number of rows removed.
func (r *IdentityProviderRepository) DeleteConfigExcept(ctx context.Context, keep []string) (int64, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM identity_providers WHERE source = 'config' AND NOT (id = ANY($1))`, nonNilScopes(keep))
	if err != nil {
		return 0, fmt.Errorf("repo: prune config identity providers: %w", err)
	}
	return tag.RowsAffected(), nil
}

func nonNilScopes(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
