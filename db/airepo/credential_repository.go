package airepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/secretbox"
)

// Credential scopes (ai_credentials.scope).
const (
	ScopeOperator     = "operator"
	ScopeOrganization = "organization"
	ScopeProject      = "project"
)

// Credential providers (ai_credentials.provider).
const (
	ProviderAnthropic        = "anthropic"
	ProviderOpenAICompatible = "openai_compatible"
)

// credentialAADPurpose keeps a ciphertext sealed for another purpose from
// opening as a credential.
const credentialAADPurpose = "ai-credential"

// CredentialSecretAAD is the secretbox additional authenticated data for a
// credential's API key: scope, scope id and row id. A
// ciphertext copied to another row or scope no longer decrypts. scopeID is
// empty for the operator scope.
func CredentialSecretAAD(scope, scopeID, id string) []byte {
	return secretbox.AAD(credentialAADPurpose, scope, scopeID, id)
}

// Credential is one ai_credentials row. ScopeID is empty for the operator
// scope. Secret is the sealed API key; it is never returned by the API.
type Credential struct {
	ID             string
	Scope          string
	ScopeID        string
	Provider       string
	BaseURL        string
	Secret         secretbox.Sealed
	FastModel      string
	SmartModel     string
	Enabled        bool
	LastVerifiedAt *time.Time
	LastError      string
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// NewCredential is the input of Create. The caller generates ID because the
// secret's AAD (CredentialSecretAAD) contains it and must be sealed first.
type NewCredential struct {
	ID         string
	Scope      string
	ScopeID    string
	Provider   string
	BaseURL    string
	Secret     secretbox.Sealed
	FastModel  string
	SmartModel string
	CreatedBy  string
}

// UpdateCredential is the input of Update. A nil Secret keeps the stored key.
type UpdateCredential struct {
	BaseURL    string
	FastModel  string
	SmartModel string
	Secret     *secretbox.Sealed
}

// CredentialRepository reads and writes ai_credentials.
type CredentialRepository struct {
	db *pgxpool.Pool
}

// NewCredentialRepository returns a repository backed by db.
func NewCredentialRepository(db *pgxpool.Pool) *CredentialRepository {
	return &CredentialRepository{db: db}
}

const credentialColumns = `id, scope, COALESCE(scope_id::text, ''), provider, base_url,
	secret_ciphertext, secret_nonce, secret_key_id, fast_model, smart_model, enabled,
	last_verified_at, last_error, created_by, created_at, updated_at`

func scanCredential(row pgx.Row) (Credential, error) {
	var c Credential
	err := row.Scan(&c.ID, &c.Scope, &c.ScopeID, &c.Provider, &c.BaseURL,
		&c.Secret.Ciphertext, &c.Secret.Nonce, &c.Secret.KeyID, &c.FastModel, &c.SmartModel, &c.Enabled,
		&c.LastVerifiedAt, &c.LastError, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

// nullIfEmpty maps the operator scope's empty scope id to SQL NULL.
func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Create inserts a credential. It returns ErrScopeTaken when the scope already
// has one and ErrInvalid when a CHECK constraint rejects the row.
func (r *CredentialRepository) Create(ctx context.Context, in NewCredential) (Credential, error) {
	c, err := scanCredential(r.db.QueryRow(ctx, `
		INSERT INTO ai_credentials (id, scope, scope_id, provider, base_url,
			secret_ciphertext, secret_nonce, secret_key_id, fast_model, smart_model, created_by)
		VALUES ($1, $2, $3::uuid, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING `+credentialColumns,
		in.ID, in.Scope, nullIfEmpty(in.ScopeID), in.Provider, in.BaseURL,
		in.Secret.Ciphertext, in.Secret.Nonce, in.Secret.KeyID, in.FastModel, in.SmartModel, in.CreatedBy))
	if err != nil {
		return Credential{}, mapWriteError(err, "create credential")
	}
	return c, nil
}

// Get returns the credential with id, or ErrNotFound.
func (r *CredentialRepository) Get(ctx context.Context, id string) (Credential, error) {
	c, err := scanCredential(r.db.QueryRow(ctx,
		`SELECT `+credentialColumns+` FROM ai_credentials WHERE id = $1`, id))
	if err != nil {
		return Credential{}, notFoundOr(err, "get credential")
	}
	return c, nil
}

// GetByScope returns the scope's credential, or ErrNotFound. scopeID is empty
// for the operator scope.
func (r *CredentialRepository) GetByScope(ctx context.Context, scope, scopeID string) (Credential, error) {
	c, err := scanCredential(r.db.QueryRow(ctx,
		`SELECT `+credentialColumns+` FROM ai_credentials
		 WHERE scope = $1 AND scope_id IS NOT DISTINCT FROM $2::uuid`,
		scope, nullIfEmpty(scopeID)))
	if err != nil {
		return Credential{}, notFoundOr(err, "get credential by scope")
	}
	return c, nil
}

// List returns every credential ordered by id. It exists for master-key
// rotation; the set is small (at most one per organization or project that
// opted in).
func (r *CredentialRepository) List(ctx context.Context) ([]Credential, error) {
	rows, err := r.db.Query(ctx, `SELECT `+credentialColumns+` FROM ai_credentials ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("airepo: list credentials: %w", err)
	}
	defer rows.Close()
	var out []Credential
	for rows.Next() {
		c, err := scanCredential(rows)
		if err != nil {
			return nil, fmt.Errorf("airepo: scan credential: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("airepo: list credentials: %w", err)
	}
	return out, nil
}

// Update changes the base URL and models, and the sealed key when in.Secret is
// set. It returns ErrNotFound for an unknown id and ErrInvalid when a CHECK
// constraint rejects the result. The write happens only while the row still has
// the base URL, models and sealed key of expected (etag.ErrMismatch otherwise),
// so the caller's etag check and this write are one atomic step.
func (r *CredentialRepository) Update(ctx context.Context, id string, in UpdateCredential, expected Credential) (Credential, error) {
	var ciphertext, nonce []byte
	var keyID *string
	if in.Secret != nil {
		ciphertext, nonce, keyID = in.Secret.Ciphertext, in.Secret.Nonce, &in.Secret.KeyID
	}
	c, err := scanCredential(r.db.QueryRow(ctx, `
		UPDATE ai_credentials SET
			base_url = $2, fast_model = $3, smart_model = $4,
			secret_ciphertext = COALESCE($5, secret_ciphertext),
			secret_nonce      = COALESCE($6, secret_nonce),
			secret_key_id     = COALESCE($7, secret_key_id),
			updated_at = now()
		WHERE id = $1 AND base_url = $8 AND fast_model = $9 AND smart_model = $10 AND secret_nonce = $11
		RETURNING `+credentialColumns,
		id, in.BaseURL, in.FastModel, in.SmartModel, ciphertext, nonce, keyID,
		expected.BaseURL, expected.FastModel, expected.SmartModel, expected.Secret.Nonce))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			if _, getErr := r.Get(ctx, id); getErr != nil {
				return Credential{}, getErr
			}
			return Credential{}, etag.ErrMismatch
		}
		return Credential{}, mapWriteError(err, "update credential")
	}
	return c, nil
}

// SetEnabled turns the credential on or off without deleting it.
func (r *CredentialRepository) SetEnabled(ctx context.Context, id string, enabled bool) (Credential, error) {
	c, err := scanCredential(r.db.QueryRow(ctx, `
		UPDATE ai_credentials SET enabled = $2, updated_at = now() WHERE id = $1
		RETURNING `+credentialColumns, id, enabled))
	if err != nil {
		return Credential{}, notFoundOr(err, "set credential enabled")
	}
	return c, nil
}

// RecordVerification stores the outcome of a connectivity check. A non-nil
// verifiedAt records a success (and lastError should be empty); nil records a
// failure and keeps the previous success time. lastError must not contain the
// key.
func (r *CredentialRepository) RecordVerification(ctx context.Context, id string, verifiedAt *time.Time, lastError string) (Credential, error) {
	c, err := scanCredential(r.db.QueryRow(ctx, `
		UPDATE ai_credentials SET
			last_verified_at = COALESCE($2, last_verified_at), last_error = $3, updated_at = now()
		WHERE id = $1
		RETURNING `+credentialColumns, id, verifiedAt, lastError))
	if err != nil {
		return Credential{}, notFoundOr(err, "record credential verification")
	}
	return c, nil
}

// Delete removes the credential and, by cascade, its daily usage. Run records
// keep existing with a NULL credential. It returns ErrNotFound for an unknown
// id.
func (r *CredentialRepository) Delete(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM ai_credentials WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("airepo: delete credential: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RewrapSecret replaces the sealed key with next, but only if the row still
// holds old (compared by key id and nonce, which is unique per encryption). It
// reports false, without error, when the row is gone or was changed since old
// was read, so a key rotation never overwrites a key the user just replaced.
func (r *CredentialRepository) RewrapSecret(ctx context.Context, id string, old, next secretbox.Sealed) (bool, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE ai_credentials SET
			secret_ciphertext = $4, secret_nonce = $5, secret_key_id = $6, updated_at = now()
		WHERE id = $1 AND secret_key_id = $2 AND secret_nonce = $3`,
		id, old.KeyID, old.Nonce, next.Ciphertext, next.Nonce, next.KeyID)
	if err != nil {
		return false, fmt.Errorf("airepo: rewrap credential secret: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
