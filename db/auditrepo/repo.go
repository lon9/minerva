// Package auditrepo implements Postgres-backed repositories for Audit Log
// Service's metadata schema (db/audit/migrations): per-Project retention
// policy and, from Phase 7, archive runs. The event stream itself lives in
// ClickHouse and is handled by db/auditchrepo (audit-log-design.md 4章).
package auditrepo

import (
	"errors"

	"github.com/lon9/minerva/pkg/dbquery"
)

// querier is satisfied by *pgxpool.Pool and pgx.Tx, so repositories work
// standalone or inside a caller-managed transaction.
type querier = dbquery.Querier

var (
	// ErrProjectIDRequired is returned when a call is made without a project_id.
	ErrProjectIDRequired = errors.New("auditrepo: project_id is required")
	// ErrInvalidRetentionClass is returned for a retention_class outside the
	// finite set the ClickHouse partitioning supports (audit-log-design.md 4.1節).
	ErrInvalidRetentionClass = errors.New("auditrepo: invalid retention_class")
	// ErrArchiveBucketRequired is returned when archive_enabled is set without
	// an archive_bucket (audit-log-design.md 4.5節).
	ErrArchiveBucketRequired = errors.New("auditrepo: archive_bucket is required when archive is enabled")
	// ErrArchiveBucketLocked is returned when the bucket of a Project whose
	// archive is enabled would change. The bucket may only change while the
	// archive is disabled, so each bucket holds one unbroken manifest chain
	// (4.5節).
	ErrArchiveBucketLocked = errors.New("auditrepo: archive_bucket cannot change while archive is enabled")
)
