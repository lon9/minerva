package auditrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/pkg/etag"
)

// DefaultRetentionClass applies to a Project with no stored policy, and to
// events written while the policy store is unreachable (audit-log-design.md
// 4.2節).
const DefaultRetentionClass = "90d"

// validRetentionClasses mirrors the CHECK constraint on
// audit_retention_policies.retention_class. The set is finite because the
// class is part of the ClickHouse partition key (4.1節).
var validRetentionClasses = map[string]struct{}{
	"30d":  {},
	"90d":  {},
	"365d": {},
}

// RetentionPolicy mirrors one row of audit_retention_policies (4.2節).
// RetentionClass only applies to events written after the change; existing
// rows keep the class they were written with. UpdatedAt is zero for a policy
// that has never been stored.
type RetentionPolicy struct {
	ProjectID      string
	RetentionClass string
	ArchiveEnabled bool
	ArchiveBucket  string
	UpdatedAt      time.Time
}

type RetentionPolicyRepository struct {
	db querier
}

func NewRetentionPolicyRepository(db querier) *RetentionPolicyRepository {
	return &RetentionPolicyRepository{db: db}
}

// Get returns the stored policy for projectID, or the defaults (90d, archive
// off) when none exists. The default is not persisted.
func (r *RetentionPolicyRepository) Get(ctx context.Context, projectID string) (RetentionPolicy, error) {
	if projectID == "" {
		return RetentionPolicy{}, ErrProjectIDRequired
	}
	var p RetentionPolicy
	err := r.db.QueryRow(ctx,
		`SELECT project_id, retention_class, archive_enabled, archive_bucket, updated_at
		 FROM audit_retention_policies WHERE project_id = $1`,
		projectID,
	).Scan(&p.ProjectID, &p.RetentionClass, &p.ArchiveEnabled, &p.ArchiveBucket, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RetentionPolicy{ProjectID: projectID, RetentionClass: DefaultRetentionClass}, nil
	}
	if err != nil {
		return RetentionPolicy{}, fmt.Errorf("auditrepo: get retention policy: %w", err)
	}
	return p, nil
}

// Upsert stores policy for its project, replacing any existing row, and
// returns the stored row. Business rules such as the pinned class of the
// internal Project and the archive-disable confirmation (4.3節) belong to the
// caller. expected is the policy the caller read (the defaults when none was
// stored): a row that no longer matches it is left alone (etag.ErrMismatch), so
// the caller's etag check and this write are one atomic step.
func (r *RetentionPolicyRepository) Upsert(ctx context.Context, policy, expected RetentionPolicy) (RetentionPolicy, error) {
	if policy.ProjectID == "" {
		return RetentionPolicy{}, ErrProjectIDRequired
	}
	if _, ok := validRetentionClasses[policy.RetentionClass]; !ok {
		return RetentionPolicy{}, fmt.Errorf("%w: %q", ErrInvalidRetentionClass, policy.RetentionClass)
	}
	if policy.ArchiveEnabled && policy.ArchiveBucket == "" {
		return RetentionPolicy{}, ErrArchiveBucketRequired
	}
	// The WHERE clause makes the expected-values and bucket-lock checks atomic
	// with the write: a row is only updated while it still holds expected, and one
	// whose archive is enabled only when the bucket stays the same. No returned row
	// then means one of the two refused (the INSERT path always returns).
	var saved RetentionPolicy
	err := r.db.QueryRow(ctx,
		`INSERT INTO audit_retention_policies AS p (project_id, retention_class, archive_enabled, archive_bucket)
		 VALUES ($1, $2, $3, $4)
		 ON CONFLICT (project_id) DO UPDATE
		   SET retention_class = EXCLUDED.retention_class,
		       archive_enabled = EXCLUDED.archive_enabled,
		       archive_bucket = EXCLUDED.archive_bucket,
		       updated_at = now()
		   WHERE p.retention_class = $5 AND p.archive_enabled = $6 AND p.archive_bucket = $7
		     AND (NOT p.archive_enabled OR p.archive_bucket = EXCLUDED.archive_bucket)
		 RETURNING project_id, retention_class, archive_enabled, archive_bucket, updated_at`,
		policy.ProjectID, policy.RetentionClass, policy.ArchiveEnabled, policy.ArchiveBucket,
		expected.RetentionClass, expected.ArchiveEnabled, expected.ArchiveBucket,
	).Scan(&saved.ProjectID, &saved.RetentionClass, &saved.ArchiveEnabled, &saved.ArchiveBucket, &saved.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		current, getErr := r.Get(ctx, policy.ProjectID)
		if getErr != nil {
			return RetentionPolicy{}, getErr
		}
		if current.RetentionClass != expected.RetentionClass || current.ArchiveEnabled != expected.ArchiveEnabled || current.ArchiveBucket != expected.ArchiveBucket {
			return RetentionPolicy{}, etag.ErrMismatch
		}
		return RetentionPolicy{}, ErrArchiveBucketLocked
	}
	if err != nil {
		return RetentionPolicy{}, fmt.Errorf("auditrepo: upsert retention policy: %w", err)
	}
	return saved, nil
}

// DisableArchive turns archive_enabled off for projectID and leaves every
// other column alone (the retention class governs events already written).
// It only updates: a project with no stored policy already reads as archive
// off (see Get), and creating a row for a project being deleted would only
// leave debris. Idempotent, and a repeat on an already-off policy writes
// nothing, so updated_at keeps the time of the change that mattered.
func (r *RetentionPolicyRepository) DisableArchive(ctx context.Context, projectID string) error {
	if projectID == "" {
		return ErrProjectIDRequired
	}
	if _, err := r.db.Exec(ctx,
		`UPDATE audit_retention_policies
		 SET archive_enabled = false, updated_at = now()
		 WHERE project_id = $1 AND archive_enabled`,
		projectID,
	); err != nil {
		return fmt.Errorf("auditrepo: disable archive: %w", err)
	}
	return nil
}

// ListArchiveEnabled returns every policy with archive_enabled, ordered by
// project_id, for the archive job to walk. The set is bounded by the Projects
// that opted into archiving.
func (r *RetentionPolicyRepository) ListArchiveEnabled(ctx context.Context) ([]RetentionPolicy, error) {
	rows, err := r.db.Query(ctx,
		`SELECT project_id, retention_class, archive_enabled, archive_bucket, updated_at
		 FROM audit_retention_policies WHERE archive_enabled ORDER BY project_id`)
	if err != nil {
		return nil, fmt.Errorf("auditrepo: list archive-enabled policies: %w", err)
	}
	defer rows.Close()

	var out []RetentionPolicy
	for rows.Next() {
		var p RetentionPolicy
		if err := rows.Scan(&p.ProjectID, &p.RetentionClass, &p.ArchiveEnabled, &p.ArchiveBucket, &p.UpdatedAt); err != nil {
			return nil, fmt.Errorf("auditrepo: scan archive-enabled policy: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("auditrepo: list archive-enabled policies: %w", err)
	}
	return out, nil
}
