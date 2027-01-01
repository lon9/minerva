package repo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// User mirrors one row of the users table (design doc 5). Users are global
// principals, not scoped to any Project.
type User struct {
	ID        string
	Email     string
	CreatedAt time.Time
	// DeactivatedAt is nil for an active user (ADR-0139).
	DeactivatedAt *time.Time
}

// UserRepository has no Create/Update/Delete: Users are only ever created
// by Phase 6's Google-login JIT-provisioning flow (design doc 3), never by
// IAM Admin CRUD, so this repository is read-only.
type UserRepository struct {
	db querier
}

func NewUserRepository(db querier) *UserRepository {
	return &UserRepository{db: db}
}

func (r *UserRepository) GetByID(ctx context.Context, id string) (User, error) {
	var u User
	err := r.db.QueryRow(ctx, `SELECT id, email, created_at, deactivated_at FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Email, &u.CreatedAt, &u.DeactivatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("repo: get user: %w", err)
	}
	return u, nil
}

// List returns up to pageSize users ordered by id, starting after
// pageToken (the previous page's last id, or "" for the first page). The
// returned nextPageToken is "" once the last page has been reached.
//
// Ordering by id rather than created_at keeps the keyset stable even if two
// users are created in the same instant (created_at is not unique), at the
// cost of listing users in an order unrelated to signup time - acceptable
// since ListUsers has no documented ordering requirement (iam_admin.proto).
func (r *UserRepository) List(ctx context.Context, pageSize int, pageToken string) (users []User, nextPageToken string, err error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, email, created_at, deactivated_at FROM users WHERE ($2 = '' OR id > $2::uuid) ORDER BY id LIMIT $1`,
		pageSize, pageToken,
	)
	if err != nil {
		return nil, "", fmt.Errorf("repo: list users: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.CreatedAt, &u.DeactivatedAt); err != nil {
			return nil, "", fmt.Errorf("repo: scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("repo: list users: %w", err)
	}

	if len(users) == pageSize && pageSize > 0 {
		nextPageToken = users[len(users)-1].ID
	}
	return users, nextPageToken, nil
}

// GetByIDs returns the users among ids that exist, ordered by id. Unknown ids
// are skipped, not an error.
func (r *UserRepository) GetByIDs(ctx context.Context, ids []string) ([]User, error) {
	rows, err := r.db.Query(ctx,
		`SELECT id, email, created_at, deactivated_at FROM users WHERE id = ANY($1::uuid[]) ORDER BY id`,
		ids,
	)
	if err != nil {
		return nil, fmt.Errorf("repo: get users by ids: %w", err)
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.CreatedAt, &u.DeactivatedAt); err != nil {
			return nil, fmt.Errorf("repo: scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("repo: get users by ids: %w", err)
	}
	return users, nil
}

// FindOrCreateByExternalIdentity resolves provider+providerSubject to a
// User, JIT-provisioning both the User and its user_external_identities
// link on first login (design doc 3). It implements
// hydralogin.UserResolver.
//
// The lookup-then-insert is expressed as a single statement so a
// concurrent double-login for the same (provider, providerSubject) fails
// with a unique-violation error rather than leaving an orphaned User row:
// under READ COMMITTED, the losing statement blocks on the
// UNIQUE(provider, provider_subject) row lock and then errors out once the
// winner commits, rolling back its own new_user insert atomically with it.
// Callers should treat that failure as a transient authentication error
// the principal can simply retry (a fresh login attempt).
func (r *UserRepository) FindOrCreateByExternalIdentity(ctx context.Context, provider, providerSubject, email string) (string, error) {
	userID, _, err := r.ResolveExternalIdentity(ctx, provider, providerSubject, email)
	return userID, err
}

// ResolveExternalIdentity is FindOrCreateByExternalIdentity that also reports
// whether this call JIT-provisioned the User (created is true only for the login
// that made the User; every later login of the same identity gets false). It
// implements hydralogin.UserResolver, which records the provisioning in the audit
// log (audit-log-design.md 1.1節).
func (r *UserRepository) ResolveExternalIdentity(ctx context.Context, provider, providerSubject, email string) (userID string, created bool, err error) {
	err = r.db.QueryRow(ctx, `
		WITH existing AS (
			SELECT user_id FROM user_external_identities
			WHERE provider = $1 AND provider_subject = $2
		),
		new_user AS (
			INSERT INTO users (email)
			SELECT $3 WHERE NOT EXISTS (SELECT 1 FROM existing)
			RETURNING id
		),
		new_identity AS (
			INSERT INTO user_external_identities (user_id, provider, provider_subject, email)
			SELECT id, $1, $2, $3 FROM new_user
			RETURNING user_id
		)
		SELECT user_id, false FROM existing
		UNION ALL
		SELECT user_id, true FROM new_identity
	`, provider, providerSubject, email).Scan(&userID, &created)
	if err != nil {
		return "", false, fmt.Errorf("repo: find or create user by external identity: %w", err)
	}
	return userID, created, nil
}

// SetDeactivated deactivates (true) or reactivates (false) the user. Deactivating
// an already deactivated user keeps its first timestamp. It returns ErrNotFound
// when no such user exists (ADR-0139).
func (r *UserRepository) SetDeactivated(ctx context.Context, id string, deactivated bool) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE users SET deactivated_at = CASE WHEN $2 THEN COALESCE(deactivated_at, now()) ELSE NULL END WHERE id = $1`,
		id, deactivated,
	)
	if err != nil {
		return fmt.Errorf("repo: set user deactivated: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListDeactivatedUserIDs returns the ids of every deactivated user. The set is
// small by nature (only people who were removed), so it is not paginated; IAM
// Authz reads it to deny them (ADR-0139).
func (r *UserRepository) ListDeactivatedUserIDs(ctx context.Context) ([]string, error) {
	rows, err := r.db.Query(ctx, `SELECT id FROM users WHERE deactivated_at IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("repo: list deactivated users: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("repo: scan deactivated user: %w", err)
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
