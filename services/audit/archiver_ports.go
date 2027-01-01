package audit

import (
	"context"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
)

// ArchiveEventSource reads a project's events by recorded_at.
// *auditchrepo.EventRepository satisfies it.
type ArchiveEventSource interface {
	ListForExport(ctx context.Context, f auditchrepo.ExportFilter) (auditchrepo.ExportPage, error)
}

// ArchiveRuns records the outcome of each run. *auditrepo.ArchiveRunRepository
// satisfies it.
type ArchiveRuns interface {
	Begin(ctx context.Context, projectID, bucket string, watermark time.Time) (auditrepo.ArchiveRun, error)
	Succeed(ctx context.Context, id, manifestSHA256, keyID string) error
	Fail(ctx context.Context, id, message string) error
	LatestSucceeded(ctx context.Context, projectID string) (auditrepo.SucceededRun, bool, error)
}

// ArchiveLock makes the job single-instance per project.
// *auditrepo.ArchiveLocker satisfies it.
type ArchiveLock interface {
	TryLock(ctx context.Context, projectID string) (release func(), ok bool, err error)
}

// ArchiveObjectStore writes one object into a project's bucket. It never
// deletes or reads: the archive credentials are write-only (ADR-0051). The
// chain head lives in Postgres (audit_archive_runs) for that reason.
type ArchiveObjectStore interface {
	Put(ctx context.Context, projectID, bucket, key string, data []byte) error
}
