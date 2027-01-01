package notificationrepo

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/pkg/apipage"
)

const (
	// DefaultPageSize applies when ListOptions.PageSize is not positive.
	DefaultPageSize = 50
	// MaxPageSize caps ListOptions.PageSize.
	MaxPageSize = 200
)

// visibilityPredicate is design doc 5章's shared rule for which
// notification_events rows recipientID may see: PRINCIPAL events addressed
// to them, every GLOBAL event (never duplicated into
// notification_recipients), and PROJECT/OPERATOR events fanned out to them.
// Every query that uses it must bind recipientID as its first argument ($1):
// the fragment is written assuming that position.
const visibilityPredicate = `(
	(e.scope = 'PRINCIPAL' AND e.principal_id = $1)
	OR e.scope = 'GLOBAL'
	OR (e.scope IN ('PROJECT', 'OPERATOR')
	    AND EXISTS (SELECT 1 FROM notification_recipients nr
	                WHERE nr.notification_event_id = e.id AND nr.recipient_id = $1))
)`

// Cursor is the keyset position after the last event of a page: the next
// page starts strictly after it in (occurred_at, id) DESC order.
type Cursor struct {
	OccurredAt time.Time
	ID         string
}

// EventWithRead is a notification_events row plus recipient-specific read
// state (design doc 5章's notification_reads.read_at). ReadAt is nil when the
// recipient has not read it.
type EventWithRead struct {
	Event
	ReadAt *time.Time
}

// ListOptions configures EventRepository.List.
type ListOptions struct {
	// UnreadOnly restricts the page to events the recipient has not read.
	UnreadOnly bool
	// MinSeverity, when one of "INFO"/"WARNING"/"ERROR", restricts the page to
	// events at that severity or higher (INFO < WARNING < ERROR). Empty means
	// no filter.
	MinSeverity string
	// Cursor resumes after a previous page's last event. nil starts at the
	// newest event.
	Cursor *Cursor
	// PageSize is clamped to [1, MaxPageSize], defaulting to DefaultPageSize
	// when not positive.
	PageSize int
}

// severityRank orders severities low to high for a >= comparison. Unknown
// values rank below every known severity so an unrecognized MinSeverity
// value would filter out everything, rather than silently returning a
// broader page.
var severityRank = map[string]int{"INFO": 1, "WARNING": 2, "ERROR": 3}

// severityRankExpr is the SQL CASE expression event_query.go's queries
// compare against $N when MinSeverity is set.
const severityRankExpr = `(CASE e.severity WHEN 'ERROR' THEN 3 WHEN 'WARNING' THEN 2 WHEN 'INFO' THEN 1 ELSE 0 END)`

// Page is one keyset page of List's results.
type Page struct {
	Events []EventWithRead
	// Next is the cursor for the following page, or nil if this was the last.
	Next *Cursor
}

func clampPageSize(n int) int {
	return apipage.Clamp(n, DefaultPageSize, MaxPageSize)
}

// List returns one keyset page of notification_events visible to
// recipientID (visibilityPredicate), newest first, each annotated with its
// read_at for recipientID. It supersedes Phase 2's ListUnread now that both
// the unread-only and full views share one query (design doc 7章
// ListNotifications).
func (r *EventRepository) List(ctx context.Context, recipientID string, opts ListOptions) (Page, error) {
	pageSize := clampPageSize(opts.PageSize)
	conds := []string{visibilityPredicate}
	args := []any{recipientID}
	if opts.UnreadOnly {
		conds = append(conds, "nr_read.read_at IS NULL")
	}
	if rank, ok := severityRank[opts.MinSeverity]; ok {
		conds = append(conds, fmt.Sprintf("%s >= $%d", severityRankExpr, len(args)+1))
		args = append(args, rank)
	}
	if opts.Cursor != nil {
		conds = append(conds, fmt.Sprintf("(e.occurred_at, e.id) < ($%d, $%d)", len(args)+1, len(args)+2))
		args = append(args, opts.Cursor.OccurredAt, opts.Cursor.ID)
	}
	query := `
		SELECT e.id, e.event_type, e.source_service, e.scope, e.project_id, e.principal_id, e.occurred_at, e.payload, e.severity, nr_read.read_at
		FROM notification_events e
		LEFT JOIN notification_reads nr_read
		  ON nr_read.notification_event_id = e.id AND nr_read.recipient_id = $1
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY e.occurred_at DESC, e.id DESC
		LIMIT ` + strconv.Itoa(pageSize+1) // one extra row tells whether a next page exists

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return Page{}, fmt.Errorf("notificationrepo: list: %w", err)
	}
	defer rows.Close()

	events := make([]EventWithRead, 0, pageSize+1)
	for rows.Next() {
		var e EventWithRead
		if err := rows.Scan(&e.ID, &e.EventType, &e.SourceService, &e.Scope, &e.ProjectID, &e.PrincipalID, &e.OccurredAt, &e.Payload, &e.Severity, &e.ReadAt); err != nil {
			return Page{}, fmt.Errorf("notificationrepo: scan event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return Page{}, fmt.Errorf("notificationrepo: list: %w", err)
	}

	if len(events) <= pageSize {
		return Page{Events: events}, nil
	}
	events = events[:pageSize]
	last := events[pageSize-1]
	return Page{Events: events, Next: &Cursor{OccurredAt: last.OccurredAt, ID: last.ID}}, nil
}

// Watermark returns the keyset position of the most recent event visible to
// recipientID, or the zero Cursor if none exist. WatchNotifications uses it
// to start its catch-up loop after everything that already exists at the
// moment the stream opens - the RPC delivers new events only,
// ListNotifications is what a reconnecting client uses to backfill anything
// missed while disconnected (design doc 6章).
func (r *EventRepository) Watermark(ctx context.Context, recipientID string) (Cursor, error) {
	var c Cursor
	err := r.db.QueryRow(ctx, `
		SELECT e.occurred_at, e.id
		FROM notification_events e
		WHERE `+visibilityPredicate+`
		ORDER BY e.occurred_at DESC, e.id DESC
		LIMIT 1`,
		recipientID,
	).Scan(&c.OccurredAt, &c.ID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Cursor{}, nil
		}
		return Cursor{}, fmt.Errorf("notificationrepo: watermark: %w", err)
	}
	return c, nil
}

// ListSince returns notification_events visible to recipientID that occur
// strictly after the given cursor, oldest first, capped at limit. It backs
// WatchNotifications' catch-up loop: the caller loops (advancing the cursor
// to the last event returned) until it gets back fewer than limit, which
// means it has drained everything and can go back to waiting for the next
// wake signal (design doc 6章).
func (r *EventRepository) ListSince(ctx context.Context, recipientID string, after Cursor, limit int) ([]EventWithRead, error) {
	rows, err := r.db.Query(ctx, `
		SELECT e.id, e.event_type, e.source_service, e.scope, e.project_id, e.principal_id, e.occurred_at, e.payload, e.severity, nr_read.read_at
		FROM notification_events e
		LEFT JOIN notification_reads nr_read
		  ON nr_read.notification_event_id = e.id AND nr_read.recipient_id = $1
		WHERE `+visibilityPredicate+`
		  AND (e.occurred_at, e.id) > ($2, $3)
		ORDER BY e.occurred_at ASC, e.id ASC
		LIMIT `+strconv.Itoa(clampPageSize(limit)),
		recipientID, after.OccurredAt, after.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: list since: %w", err)
	}
	defer rows.Close()

	var events []EventWithRead
	for rows.Next() {
		var e EventWithRead
		if err := rows.Scan(&e.ID, &e.EventType, &e.SourceService, &e.Scope, &e.ProjectID, &e.PrincipalID, &e.OccurredAt, &e.Payload, &e.Severity, &e.ReadAt); err != nil {
			return nil, fmt.Errorf("notificationrepo: scan event: %w", err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notificationrepo: list since: %w", err)
	}
	return events, nil
}

// Visible reports whether eventID exists and is addressed to recipientID
// (visibilityPredicate). MarkAsRead uses it to refuse marking an event the
// caller cannot see, indistinguishable from a nonexistent one.
func (r *EventRepository) Visible(ctx context.Context, recipientID, eventID string) (bool, error) {
	var exists bool
	err := r.db.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM notification_events e
			WHERE e.id = $2 AND `+visibilityPredicate+`
		)`,
		recipientID, eventID,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("notificationrepo: visible: %w", err)
	}
	return exists, nil
}

// CountUnread returns how many notification_events rows recipientID can see
// and has not read (design doc 7章 GetUnreadCount).
func (r *EventRepository) CountUnread(ctx context.Context, recipientID string) (int64, error) {
	var count int64
	err := r.db.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM notification_events e
		LEFT JOIN notification_reads nr_read
		  ON nr_read.notification_event_id = e.id AND nr_read.recipient_id = $1
		WHERE nr_read.read_at IS NULL AND `+visibilityPredicate,
		recipientID,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("notificationrepo: count unread: %w", err)
	}
	return count, nil
}
