package pubsubrepo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Revocation is one revoked user public key of a Project, the source data of
// the Account JWT's revocations.
type Revocation struct {
	ProjectID     string
	UserPublicKey string
	RevokedAt     time.Time
}

// RevocationRepository persists pubsub_credential_revocations.
type RevocationRepository struct {
	pool *pgxpool.Pool
}

// NewRevocationRepository returns a RevocationRepository backed by pool.
func NewRevocationRepository(pool *pgxpool.Pool) *RevocationRepository {
	return &RevocationRepository{pool: pool}
}

// Add records the revocation. Revoking the same key again keeps the first
// revoked_at (the earlier time is the one the Account JWT already carries).
func (r *RevocationRepository) Add(ctx context.Context, projectID, userPublicKey string) error {
	if _, err := r.pool.Exec(ctx,
		`INSERT INTO pubsub_credential_revocations (project_id, user_public_key)
		 VALUES ($1, $2) ON CONFLICT DO NOTHING`, projectID, userPublicKey); err != nil {
		return fmt.Errorf("pubsubrepo: add revocation: %w", err)
	}
	return nil
}

// List returns every revocation of the Project.
func (r *RevocationRepository) List(ctx context.Context, projectID string) ([]Revocation, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT project_id, user_public_key, revoked_at FROM pubsub_credential_revocations
		 WHERE project_id = $1 ORDER BY revoked_at, user_public_key`, projectID)
	if err != nil {
		return nil, fmt.Errorf("pubsubrepo: list revocations: %w", err)
	}
	defer rows.Close()
	var out []Revocation
	for rows.Next() {
		var rev Revocation
		if err := rows.Scan(&rev.ProjectID, &rev.UserPublicKey, &rev.RevokedAt); err != nil {
			return nil, fmt.Errorf("pubsubrepo: scan revocation: %w", err)
		}
		out = append(out, rev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("pubsubrepo: list revocations: %w", err)
	}
	return out, nil
}

// DeleteRevokedBefore drops revocations older than cutoff and returns how many.
// The cutoff is the oldest moment a still-valid user JWT could have been
// issued, so a dropped key can no longer authenticate anyway.
func (r *RevocationRepository) DeleteRevokedBefore(ctx context.Context, cutoff time.Time) (int, error) {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM pubsub_credential_revocations WHERE revoked_at < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("pubsubrepo: delete revocations: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
