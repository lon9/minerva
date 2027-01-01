// Package secretrepo implements the Postgres repository of Secret Service's own
// schema (db/secret/migrations): secrets, secret_versions and secret_key_usage.
//
// Every tenant-facing method takes the project id together with the secret, so a
// secret of another Project is simply not found. The package never sees a
// plaintext value: callers seal before AddVersion (with VersionAAD) and open
// what GetForAccess returns.
package secretrepo

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/pkg/secretbox"
)

// Version states as stored.
const (
	StateEnabled   = "ENABLED"
	StateDisabled  = "DISABLED"
	StateDestroyed = "DESTROYED"
)

var (
	// ErrNotFound is returned when no row of the Project matches. A soft-deleted
	// secret counts as not found for everything but Get, List, Restore.
	ErrNotFound = errors.New("secretrepo: not found")
	// ErrNameTaken is returned when the Project already has a secret of that
	// name, deleted ones included.
	ErrNameTaken = errors.New("secretrepo: name is already taken")
	// ErrTooManySecrets is returned when the Project is at its secret limit.
	ErrTooManySecrets = errors.New("secretrepo: too many secrets in the project")
	// ErrTooManyVersions is returned when the secret is at its limit of versions
	// that are not destroyed.
	ErrTooManyVersions = errors.New("secretrepo: too many versions of the secret")
	// ErrNoEnabledVersion is returned when "latest" has nothing to resolve to.
	ErrNoEnabledVersion = errors.New("secretrepo: the secret has no enabled version")
	// ErrNotDeleted is returned when Restore targets a secret that is not deleted.
	ErrNotDeleted = errors.New("secretrepo: the secret is not deleted")
	// ErrStale is returned when an Update's expected update time is no longer the
	// row's.
	ErrStale = errors.New("secretrepo: the secret was modified since it was read")
	// ErrProjectDeleted is returned when Create targets a Project whose secrets
	// have been removed by its deletion.
	ErrProjectDeleted = errors.New("secretrepo: the project is being deleted")
)

const uniqueViolation = "23505"

// VersionAAD is the secretbox additional authenticated data of one version's
// value: only immutable ids, so a ciphertext copied to another version, secret
// or Project does not decrypt (ADR-0153 Decision 2). projectID must be the
// canonical lowercase UUID, which is what this package returns.
func VersionAAD(projectID, secretID string, version int32) []byte {
	return secretbox.AAD("secret", projectID, secretID, strconv.FormatInt(int64(version), 10))
}

// Secret is one secrets row. DeleteTime is nil while the secret is live.
type Secret struct {
	ID          string
	ProjectID   string
	Name        string
	Description string
	Labels      map[string]string
	CreateTime  time.Time
	UpdateTime  time.Time
	DeleteTime  *time.Time
	// TaskID is the Task that owns the secret (ADR-0157), "" if none.
	TaskID string
}

// NewSecret is what Create inserts.
type NewSecret struct {
	ID          string
	ProjectID   string
	Name        string
	Description string
	Labels      map[string]string
	TaskID      string
}

// Update names the metadata to change; a nil field is left alone. A non-zero
// ExpectUpdateTime makes the write conditional (etag).
type Update struct {
	Description      *string
	Labels           *map[string]string
	ExpectUpdateTime time.Time
}

// ListParams selects a page of one Project's secrets, ordered by id.
type ListParams struct {
	ProjectID   string
	Name        string
	ShowDeleted bool
	AfterID     string
	Limit       int
}

// Version is the metadata of one version; it carries no value.
type Version struct {
	SecretID    string
	Number      int32
	State       string
	CreateTime  time.Time
	DestroyTime *time.Time
}

// SealedVersion is a version with its stored ciphertext. Sealed is zero for a
// destroyed version.
type SealedVersion struct {
	Version
	Sealed secretbox.Sealed
}

// RewrapRow is one ciphertext that is not sealed under the active key.
type RewrapRow struct {
	ProjectID string
	SecretID  string
	Number    int32
	Sealed    secretbox.Sealed
}

// SealFunc seals a value for the version number the repository just allocated.
type SealFunc func(version int32) (secretbox.Sealed, error)

// Repository reads and writes Secret Service's tables.
type Repository struct {
	db *pgxpool.Pool
}

// New returns a repository backed by db.
func New(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

const secretColumns = `secret_id, project_id::text, name, description, labels, create_time, update_time, delete_time, task_id`

func scanSecret(row pgx.Row) (Secret, error) {
	var s Secret
	err := row.Scan(&s.ID, &s.ProjectID, &s.Name, &s.Description, &s.Labels, &s.CreateTime, &s.UpdateTime, &s.DeleteTime, &s.TaskID)
	return s, err
}

func notFoundOr(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("secretrepo: %s: %w", what, err)
}

func labelsOrEmpty(labels map[string]string) map[string]string {
	if labels == nil {
		return map[string]string{}
	}
	return labels
}

// inTx runs fn in a transaction, committing only when it returns nil.
func (r *Repository) inTx(ctx context.Context, what string, fn func(tx pgx.Tx) error) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("secretrepo: %s: begin: %w", what, err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("secretrepo: %s: commit: %w", what, err)
	}
	return nil
}

// Create inserts a secret unless the Project already holds limit of them,
// deleted ones included. The count and the insert are serialised per Project.
func (r *Repository) Create(ctx context.Context, in NewSecret, limit int) (Secret, error) {
	var out Secret
	err := r.inTx(ctx, "create secret", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('secret:' || $1::uuid::text, 0))`, in.ProjectID); err != nil {
			return fmt.Errorf("secretrepo: lock project: %w", err)
		}
		var gone bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deleted_projects WHERE project_id = $1)`, in.ProjectID).Scan(&gone); err != nil {
			return fmt.Errorf("secretrepo: check project: %w", err)
		}
		if gone {
			return ErrProjectDeleted
		}
		var count int
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(bool_or(name = $2), false) FROM secrets WHERE project_id = $1`,
			in.ProjectID, in.Name).Scan(&count, &taken); err != nil {
			return fmt.Errorf("secretrepo: count secrets: %w", err)
		}
		// The name is checked first: at the limit, "already exists" is still the
		// more useful answer for a name that is taken.
		if taken {
			return ErrNameTaken
		}
		if count >= limit {
			return ErrTooManySecrets
		}
		s, err := scanSecret(tx.QueryRow(ctx, `
			INSERT INTO secrets (secret_id, project_id, name, description, labels, task_id)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+secretColumns,
			in.ID, in.ProjectID, in.Name, in.Description, labelsOrEmpty(in.Labels), in.TaskID))
		if err != nil {
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == uniqueViolation {
				return ErrNameTaken
			}
			return fmt.Errorf("secretrepo: insert secret: %w", err)
		}
		out = s
		return nil
	})
	return out, err
}

// Get returns the Project's secret, deleted or not.
func (r *Repository) Get(ctx context.Context, projectID, secretID string) (Secret, error) {
	s, err := scanSecret(r.db.QueryRow(ctx,
		`SELECT `+secretColumns+` FROM secrets WHERE project_id = $1 AND secret_id = $2`, projectID, secretID))
	if err != nil {
		return Secret{}, notFoundOr(err, "get secret")
	}
	return s, nil
}

// List returns up to p.Limit secrets of the Project after p.AfterID.
func (r *Repository) List(ctx context.Context, p ListParams) ([]Secret, error) {
	rows, err := r.db.Query(ctx, `
		SELECT `+secretColumns+` FROM secrets
		WHERE project_id = $1 AND secret_id > $2
		  AND ($3 = '' OR name = $3)
		  AND ($4 OR delete_time IS NULL)
		ORDER BY secret_id LIMIT $5`, p.ProjectID, p.AfterID, p.Name, p.ShowDeleted, p.Limit)
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list secrets: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Secret, error) { return scanSecret(row) })
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list secrets: %w", err)
	}
	return out, nil
}

// lockLive locks the live secret's row for the rest of tx.
func lockLive(ctx context.Context, tx pgx.Tx, projectID, secretID string) (lastVersion int32, current Secret, err error) {
	err = tx.QueryRow(ctx, `
		SELECT last_version, `+secretColumns+` FROM secrets
		WHERE project_id = $1 AND secret_id = $2 AND delete_time IS NULL FOR UPDATE`, projectID, secretID).
		Scan(&lastVersion, &current.ID, &current.ProjectID, &current.Name, &current.Description, &current.Labels,
			&current.CreateTime, &current.UpdateTime, &current.DeleteTime, &current.TaskID)
	if err != nil {
		return 0, Secret{}, notFoundOr(err, "lock secret")
	}
	return lastVersion, current, nil
}

// Update changes a live secret's metadata.
func (r *Repository) Update(ctx context.Context, projectID, secretID string, u Update) (Secret, error) {
	var out Secret
	err := r.inTx(ctx, "update secret", func(tx pgx.Tx) error {
		_, current, err := lockLive(ctx, tx, projectID, secretID)
		if err != nil {
			return err
		}
		if !u.ExpectUpdateTime.IsZero() && !u.ExpectUpdateTime.Equal(current.UpdateTime) {
			return ErrStale
		}
		description, labels := current.Description, current.Labels
		if u.Description != nil {
			description = *u.Description
		}
		if u.Labels != nil {
			labels = *u.Labels
		}
		out, err = scanSecret(tx.QueryRow(ctx, `
			UPDATE secrets SET description = $2, labels = $3, update_time = now()
			WHERE secret_id = $1 RETURNING `+secretColumns, secretID, description, labelsOrEmpty(labels)))
		if err != nil {
			return fmt.Errorf("secretrepo: update secret: %w", err)
		}
		return nil
	})
	return out, err
}

// SoftDelete marks a live secret deleted; PurgeDeleted removes it later.
func (r *Repository) SoftDelete(ctx context.Context, projectID, secretID string) (Secret, error) {
	s, err := scanSecret(r.db.QueryRow(ctx, `
		UPDATE secrets SET delete_time = now(), update_time = now()
		WHERE project_id = $1 AND secret_id = $2 AND delete_time IS NULL
		RETURNING `+secretColumns, projectID, secretID))
	if err != nil {
		return Secret{}, notFoundOr(err, "delete secret")
	}
	return s, nil
}

// Restore brings a secret back that was soft-deleted less than grace ago. An older
// one is gone even if the purge has not removed its row yet.
func (r *Repository) Restore(ctx context.Context, projectID, secretID string, grace time.Duration) (Secret, error) {
	s, err := scanSecret(r.db.QueryRow(ctx, `
		UPDATE secrets SET delete_time = NULL, update_time = now()
		WHERE project_id = $1 AND secret_id = $2 AND delete_time >= now() - make_interval(secs => $3)
		RETURNING `+secretColumns, projectID, secretID, grace.Seconds()))
	if err == nil {
		return s, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Secret{}, fmt.Errorf("secretrepo: restore secret: %w", err)
	}
	current, err := r.Get(ctx, projectID, secretID)
	if err != nil {
		return Secret{}, err
	}
	if current.DeleteTime != nil {
		return Secret{}, ErrNotFound
	}
	return Secret{}, ErrNotDeleted
}

const versionColumns = `secret_id, version, state, create_time, destroy_time`

func scanVersion(row pgx.Row) (Version, error) {
	var v Version
	err := row.Scan(&v.SecretID, &v.Number, &v.State, &v.CreateTime, &v.DestroyTime)
	return v, err
}

// countEncryption adds one encryption to the key generation's total.
func countEncryption(ctx context.Context, tx pgx.Tx, keyID string) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO secret_key_usage (key_id, encryptions) VALUES ($1, 1)
		ON CONFLICT (key_id) DO UPDATE SET encryptions = secret_key_usage.encryptions + 1`, keyID); err != nil {
		return fmt.Errorf("secretrepo: count encryption: %w", err)
	}
	return nil
}

// AddVersion allocates the next version number of a live secret, calls seal for
// it and stores the result, all in one transaction together with the key's
// encryption count. limit bounds the versions that are not destroyed.
func (r *Repository) AddVersion(ctx context.Context, projectID, secretID string, limit int, seal SealFunc) (Version, error) {
	var out Version
	err := r.inTx(ctx, "add version", func(tx pgx.Tx) error {
		last, _, err := lockLive(ctx, tx, projectID, secretID)
		if err != nil {
			return err
		}
		var live int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM secret_versions WHERE secret_id = $1 AND state <> $2`,
			secretID, StateDestroyed).Scan(&live); err != nil {
			return fmt.Errorf("secretrepo: count versions: %w", err)
		}
		if live >= limit {
			return ErrTooManyVersions
		}
		next := last + 1
		sealed, err := seal(next)
		if err != nil {
			return fmt.Errorf("secretrepo: seal version: %w", err)
		}
		out, err = scanVersion(tx.QueryRow(ctx, `
			INSERT INTO secret_versions (secret_id, version, state, ciphertext, nonce, key_id)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+versionColumns,
			secretID, next, StateEnabled, sealed.Ciphertext, sealed.Nonce, sealed.KeyID))
		if err != nil {
			return fmt.Errorf("secretrepo: insert version: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE secrets SET last_version = $2 WHERE secret_id = $1`, secretID, next); err != nil {
			return fmt.Errorf("secretrepo: advance version number: %w", err)
		}
		// Last: the counter row is shared by every writer of this key, so it is
		// locked for as short as possible.
		return countEncryption(ctx, tx, sealed.KeyID)
	})
	return out, err
}

// ListVersions returns up to limit versions of a live secret, newest first,
// older than beforeVersion (0 starts at the newest).
func (r *Repository) ListVersions(ctx context.Context, projectID, secretID string, beforeVersion int32, limit int) ([]Version, error) {
	s, err := r.Get(ctx, projectID, secretID)
	if err != nil {
		return nil, err
	}
	if s.DeleteTime != nil {
		return nil, ErrNotFound
	}
	rows, err := r.db.Query(ctx, `
		SELECT `+versionColumns+` FROM secret_versions
		WHERE secret_id = $1 AND ($2 = 0 OR version < $2)
		ORDER BY version DESC LIMIT $3`, secretID, beforeVersion, limit)
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list versions: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Version, error) { return scanVersion(row) })
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list versions: %w", err)
	}
	return out, nil
}

// UpdateVersionState moves a version of a live secret to the state decide
// returns for its current one. Destroying erases the ciphertext, nonce and key
// id; returning the current state writes nothing.
func (r *Repository) UpdateVersionState(ctx context.Context, projectID, secretID string, version int32, decide func(current string) (string, error)) (Version, error) {
	var out Version
	err := r.inTx(ctx, "update version state", func(tx pgx.Tx) error {
		if _, _, err := lockLive(ctx, tx, projectID, secretID); err != nil {
			return err
		}
		current, err := scanVersion(tx.QueryRow(ctx,
			`SELECT `+versionColumns+` FROM secret_versions WHERE secret_id = $1 AND version = $2 FOR UPDATE`, secretID, version))
		if err != nil {
			return notFoundOr(err, "get version")
		}
		next, err := decide(current.State)
		if err != nil {
			return err
		}
		if next == current.State {
			out = current
			return nil
		}
		query := `UPDATE secret_versions SET state = $3 WHERE secret_id = $1 AND version = $2 RETURNING ` + versionColumns
		if next == StateDestroyed {
			query = `UPDATE secret_versions SET state = $3, ciphertext = NULL, nonce = NULL, key_id = NULL, destroy_time = now()
				WHERE secret_id = $1 AND version = $2 RETURNING ` + versionColumns
		}
		out, err = scanVersion(tx.QueryRow(ctx, query, secretID, version, next))
		if err != nil {
			return fmt.Errorf("secretrepo: update version state: %w", err)
		}
		return nil
	})
	return out, err
}

// GetForAccess returns the version of the Project's live secret called name,
// with its ciphertext. Version 0 means latest: the highest ENABLED one. An
// explicit version is returned whatever its state, for the caller to refuse.
func (r *Repository) GetForAccess(ctx context.Context, projectID, name string, version int32) (SealedVersion, error) {
	var secretID string
	if err := r.db.QueryRow(ctx, `SELECT secret_id FROM secrets WHERE project_id = $1 AND name = $2 AND delete_time IS NULL`,
		projectID, name).Scan(&secretID); err != nil {
		return SealedVersion{}, notFoundOr(err, "get secret by name")
	}
	var v SealedVersion
	var keyID *string
	err := r.db.QueryRow(ctx, `
		SELECT `+versionColumns+`, ciphertext, nonce, key_id FROM secret_versions
		WHERE secret_id = $1 AND CASE WHEN $2 = 0 THEN state = $3 ELSE version = $2 END
		ORDER BY version DESC LIMIT 1`, secretID, version, StateEnabled).
		Scan(&v.SecretID, &v.Number, &v.State, &v.CreateTime, &v.DestroyTime, &v.Sealed.Ciphertext, &v.Sealed.Nonce, &keyID)
	if errors.Is(err, pgx.ErrNoRows) && version == 0 {
		return SealedVersion{}, ErrNoEnabledVersion
	}
	if err != nil {
		return SealedVersion{}, notFoundOr(err, "get version")
	}
	if keyID != nil {
		v.Sealed.KeyID = *keyID
	}
	return v, nil
}

// PurgeDeleted removes up to limit secrets that were deleted before cutoff,
// with their versions. Concurrent callers skip each other's rows.
func (r *Repository) PurgeDeleted(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	tag, err := r.db.Exec(ctx, `
		DELETE FROM secrets WHERE secret_id IN (
			SELECT secret_id FROM secrets WHERE delete_time < $1
			ORDER BY delete_time LIMIT $2 FOR UPDATE SKIP LOCKED)`, cutoff, limit)
	if err != nil {
		return 0, fmt.Errorf("secretrepo: purge deleted secrets: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

// DeleteProjectBatch records that the Project is deleted, so nothing is created
// in it again, and removes up to limit of its secrets.
func (r *Repository) DeleteProjectBatch(ctx context.Context, projectID string, limit int) (int, error) {
	var removed int
	err := r.inTx(ctx, "delete project secrets", func(tx pgx.Tx) error {
		// The same lock as Create: a create either commits before the mark and is
		// removed here, or sees the mark.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('secret:' || $1::uuid::text, 0))`, projectID); err != nil {
			return fmt.Errorf("secretrepo: lock project: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO deleted_projects (project_id) VALUES ($1) ON CONFLICT DO NOTHING`, projectID); err != nil {
			return fmt.Errorf("secretrepo: mark project: %w", err)
		}
		tag, err := tx.Exec(ctx, `
		DELETE FROM secrets WHERE secret_id IN (SELECT secret_id FROM secrets WHERE project_id = $1 LIMIT $2)`, projectID, limit)
		if err != nil {
			return fmt.Errorf("secretrepo: remove project secrets: %w", err)
		}
		removed = int(tag.RowsAffected())
		return nil
	})
	return removed, err
}

// ListForRewrap returns up to limit stored values that are not sealed under
// activeKeyID, in (secret_id, version) order after the given position.
func (r *Repository) ListForRewrap(ctx context.Context, activeKeyID, afterSecretID string, afterVersion int32, limit int) ([]RewrapRow, error) {
	rows, err := r.db.Query(ctx, `
		SELECT s.project_id::text, v.secret_id, v.version, v.ciphertext, v.nonce, v.key_id
		FROM secret_versions v JOIN secrets s USING (secret_id)
		WHERE v.key_id <> $1 AND (v.secret_id, v.version) > ($2, $3)
		ORDER BY v.secret_id, v.version LIMIT $4`, activeKeyID, afterSecretID, afterVersion, limit)
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list for rewrap: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RewrapRow, error) {
		var it RewrapRow
		err := row.Scan(&it.ProjectID, &it.SecretID, &it.Number, &it.Sealed.Ciphertext, &it.Sealed.Nonce, &it.Sealed.KeyID)
		return it, err
	})
	if err != nil {
		return nil, fmt.Errorf("secretrepo: list for rewrap: %w", err)
	}
	return out, nil
}

// RewrapVersion replaces a stored value with next, only while the row still
// holds old (key id and nonce), and counts the encryption of next's key. It
// reports false when the version changed or was destroyed since old was read.
func (r *Repository) RewrapVersion(ctx context.Context, secretID string, version int32, old, next secretbox.Sealed) (bool, error) {
	swapped := false
	err := r.inTx(ctx, "rewrap version", func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE secret_versions SET ciphertext = $5, nonce = $6, key_id = $7
			WHERE secret_id = $1 AND version = $2 AND key_id = $3 AND nonce = $4`,
			secretID, version, old.KeyID, old.Nonce, next.Ciphertext, next.Nonce, next.KeyID)
		if err != nil {
			return fmt.Errorf("secretrepo: rewrap version: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return nil
		}
		swapped = true
		return countEncryption(ctx, tx, next.KeyID)
	})
	if err != nil {
		return false, err
	}
	return swapped, nil
}

// KeyUsage returns the number of encryptions per master-key generation.
func (r *Repository) KeyUsage(ctx context.Context) (map[string]int64, error) {
	rows, err := r.db.Query(ctx, `SELECT key_id, encryptions FROM secret_key_usage`)
	if err != nil {
		return nil, fmt.Errorf("secretrepo: key usage: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, fmt.Errorf("secretrepo: key usage: %w", err)
		}
		out[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("secretrepo: key usage: %w", err)
	}
	return out, nil
}
