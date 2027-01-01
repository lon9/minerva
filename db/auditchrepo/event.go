// Package auditchrepo implements the ClickHouse-backed repository for Audit
// Log Service's event stream (db/auditch/migrations, audit_events;
// audit-log-design.md 4.1節). Postgres metadata lives in db/auditrepo.
//
// The repository is append-only by construction: it depends on a connection
// interface that can only prepare insert batches and run queries (no Exec), and
// it exposes no update or delete method (4.4節). Expiry is a separate,
// purpose-built path added with the archive layer (Phase 7).
package auditchrepo

import (
	"errors"
	"time"
)

const (
	// DefaultPageSize applies when ListFilter.PageSize is not positive.
	DefaultPageSize = 50
	// MaxPageSize caps ListFilter.PageSize.
	MaxPageSize = 1000

	eventIDLength = 26 // audit_events.id is FixedString(26), a ULID
)

var (
	// ErrNotFound is returned by Get when no event matches the project and id.
	ErrNotFound = errors.New("auditchrepo: not found")
	// ErrProjectIDRequired is returned by List and Get without a project_id:
	// audit queries are always scoped to one project (5章).
	ErrProjectIDRequired = errors.New("auditchrepo: project_id is required")
	// ErrDedupTokenRequired is returned by BatchInsert without a token. An
	// empty token would silently disable insert-time deduplication.
	ErrDedupTokenRequired = errors.New("auditchrepo: dedup token is required")
	// ErrInvalidEvent is returned when an event cannot be stored as a valid
	// audit_events row. Business validation (enums, occurred_at window) is the
	// writer's job (Phase 3); this only guards the table's structural needs.
	ErrInvalidEvent = errors.New("auditchrepo: invalid event")
	// ErrInvalidCursor is returned for a malformed keyset cursor.
	ErrInvalidCursor = errors.New("auditchrepo: invalid cursor")
)

// Event mirrors one audit_events row. RecordedAt is assigned by ClickHouse when
// the row is written (DEFAULT now64(3)); it is read back but never supplied.
type Event struct {
	ID             string
	ProjectID      string
	OccurredAt     time.Time
	RecordedAt     time.Time
	ActorType      string
	ActorID        string
	Action         string
	ResourceType   string
	ResourceID     string
	Outcome        string
	RetentionClass string
	SourceService  string
	TraceID        string
	RequestID      string
	Metadata       string
}

// Cursor is the keyset position after the last event of a page: the next page
// holds events strictly older than (OccurredAt, ID).
type Cursor struct {
	OccurredAt time.Time
	ID         string
}

// ListFilter selects events for List. ProjectID is required; every other
// field is optional and a zero value means "do not filter". From and To are
// both inclusive.
type ListFilter struct {
	ProjectID    string
	From, To     time.Time
	ActorID      string
	ActorType    string
	Action       string
	ResourceType string
	ResourceID   string
	Outcome      string
	Cursor       *Cursor
	PageSize     int
}

// Page is one page of List results, newest first. Next is nil on the last page.
type Page struct {
	Events []Event
	Next   *Cursor
}
