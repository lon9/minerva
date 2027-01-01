package auditrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
)

// ErrArchiveRunNotRunning is returned by Succeed and Fail when the run is not
// in the running state: it does not exist, already finished, or was abandoned
// by a newer run of the same project (see Begin). A job that gets this must
// stop without claiming its watermark.
var ErrArchiveRunNotRunning = errors.New("auditrepo: archive run is not running")

// ErrManifestHashRequired is returned by Succeed without a manifest hash: a
// succeeded run without one would leave the next manifest nothing to link to.
var ErrManifestHashRequired = errors.New("auditrepo: manifest hash is required to complete an archive run")

// ErrKeyIDRequired is returned by Succeed without a signing key id: the next run
// could not tell whether the key changed and a new public key must be published.
var ErrKeyIDRequired = errors.New("auditrepo: signing key id is required to complete an archive run")

const (
	archiveRunRunning   = "running"
	archiveRunSucceeded = "succeeded"
	archiveRunFailed    = "failed"

	abandonedRunError = "abandoned by a later run of the same project"
)

// ArchiveRun mirrors one row of audit_archive_runs (4.2節).
type ArchiveRun struct {
	ID        string
	ProjectID string
	// Bucket is where this run writes. A bucket different from the previous
	// run's starts a new manifest chain.
	Bucket string
	// Watermark is the upper bound of recorded_at this run exports.
	Watermark time.Time
	Status    string
	StartedAt time.Time
}

type ArchiveRunRepository struct {
	db querier
}

func NewArchiveRunRepository(db querier) *ArchiveRunRepository {
	return &ArchiveRunRepository{db: db}
}

// Begin records a new running run of projectID that will export up to
// watermark. The caller must hold the project's ArchiveLocker lock: any run of
// the same project still marked running is then a crashed job's leftover, and
// is marked failed in the same statement, so a project never has two running
// rows and the zombie cannot later claim a watermark (Succeed rejects it).
func (r *ArchiveRunRepository) Begin(ctx context.Context, projectID, bucket string, watermark time.Time) (ArchiveRun, error) {
	if projectID == "" {
		return ArchiveRun{}, ErrProjectIDRequired
	}
	if bucket == "" {
		return ArchiveRun{}, ErrArchiveBucketRequired
	}
	run := ArchiveRun{ID: ulid.Make().String(), ProjectID: projectID, Bucket: bucket, Status: archiveRunRunning}
	err := r.db.QueryRow(ctx,
		`WITH abandoned AS (
		   UPDATE audit_archive_runs
		   SET status = $5, completed_at = now(), error = $6
		   WHERE project_id = $2 AND status = $4
		 )
		 INSERT INTO audit_archive_runs (id, project_id, bucket, watermark, status)
		 VALUES ($1, $2, $7, $3, $4)
		 RETURNING watermark, started_at`,
		run.ID, projectID, watermark, archiveRunRunning, archiveRunFailed, abandonedRunError, bucket,
	).Scan(&run.Watermark, &run.StartedAt)
	if err != nil {
		return ArchiveRun{}, fmt.Errorf("auditrepo: begin archive run: %w", err)
	}
	return run, nil
}

// Succeed marks a running run succeeded, which makes its watermark count for
// the next run and for pruning, and records manifestSHA256 as the head the next
// manifest links to and keyID as the key that signed it. ErrArchiveRunNotRunning
// if it is not running.
func (r *ArchiveRunRepository) Succeed(ctx context.Context, id, manifestSHA256, keyID string) error {
	if manifestSHA256 == "" {
		return ErrManifestHashRequired
	}
	if keyID == "" {
		return ErrKeyIDRequired
	}
	return r.finish(ctx, id, archiveRunSucceeded, "", manifestSHA256, keyID)
}

// Fail marks a running run failed and records why. Its watermark does not
// count. ErrArchiveRunNotRunning if it is not running.
func (r *ArchiveRunRepository) Fail(ctx context.Context, id, message string) error {
	return r.finish(ctx, id, archiveRunFailed, message, "", "")
}

func (r *ArchiveRunRepository) finish(ctx context.Context, id, status, message, manifestSHA256, keyID string) error {
	tag, err := r.db.Exec(ctx,
		`UPDATE audit_archive_runs
		 SET status = $2, completed_at = now(), error = NULLIF($3, ''), manifest_sha256 = NULLIF($5, ''), key_id = NULLIF($6, '')
		 WHERE id = $1 AND status = $4`,
		id, status, message, archiveRunRunning, manifestSHA256, keyID)
	if err != nil {
		return fmt.Errorf("auditrepo: finish archive run as %s: %w", status, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrArchiveRunNotRunning
	}
	return nil
}

// SucceededRun is the newest succeeded run of a project: how far it exported,
// where, and the manifest hash the next manifest must link to.
type SucceededRun struct {
	Watermark      time.Time
	Bucket         string
	ManifestSHA256 string
	KeyID          string
}

// LatestSucceeded returns the succeeded run of projectID with the largest
// watermark. ok=false means the project has never been archived, so the next
// run starts from the beginning with a new chain.
func (r *ArchiveRunRepository) LatestSucceeded(ctx context.Context, projectID string) (run SucceededRun, ok bool, err error) {
	if projectID == "" {
		return SucceededRun{}, false, ErrProjectIDRequired
	}
	err = r.db.QueryRow(ctx,
		`SELECT watermark, bucket, manifest_sha256, key_id FROM audit_archive_runs
		 WHERE project_id = $1 AND status = $2
		 ORDER BY watermark DESC LIMIT 1`,
		projectID, archiveRunSucceeded,
	).Scan(&run.Watermark, &run.Bucket, &run.ManifestSHA256, &run.KeyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return SucceededRun{}, false, nil
	}
	if err != nil {
		return SucceededRun{}, false, fmt.Errorf("auditrepo: latest succeeded archive run: %w", err)
	}
	return run, true, nil
}

// archiveLockNamespace is the first key of the two-key Postgres advisory lock
// that makes `audit-admin archive` single-instance per Project; the second key
// is a hash of the project_id.
const archiveLockNamespace int32 = 7700001

const archiveUnlockTimeout = 5 * time.Second

// ArchiveLocker takes a Project's archive advisory lock on a dedicated
// session-level connection, so the lock is released if the process dies.
type ArchiveLocker struct {
	pool *pgxpool.Pool
}

func NewArchiveLocker(pool *pgxpool.Pool) *ArchiveLocker {
	return &ArchiveLocker{pool: pool}
}

// TryLock acquires projectID's lock without blocking. ok=false means another
// job holds it. The returned release must be called exactly once when ok.
func (l *ArchiveLocker) TryLock(ctx context.Context, projectID string) (release func(), ok bool, err error) {
	if projectID == "" {
		return nil, false, ErrProjectIDRequired
	}
	conn, err := l.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("auditrepo: acquire connection for archive lock: %w", err)
	}
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1::int4, hashtext($2))`, archiveLockNamespace, projectID).Scan(&ok); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("auditrepo: try archive lock: %w", err)
	}
	if !ok {
		conn.Release()
		return nil, false, nil
	}
	return func() {
		// The caller's ctx may already be cancelled at shutdown; unlock anyway.
		unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), archiveUnlockTimeout)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1::int4, hashtext($2))`, archiveLockNamespace, projectID)
		conn.Release()
	}, true, nil
}
