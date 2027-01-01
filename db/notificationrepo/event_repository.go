package notificationrepo

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// ListenChannel is the Postgres LISTEN/NOTIFY channel Notify publishes to
// and notification-admin's Listener subscribes to for real-time delivery
// (design doc 6章).
const ListenChannel = "notification_events"

// Event mirrors one notification_events row (design doc 3.1節/5章). ProjectID
// is set only for scope PROJECT, PrincipalID only for scope PRINCIPAL - the
// worker enforces that pairing (Phase 3, 3.3節); this repository stores
// whatever it is given without validating the pairing itself.
//
// Severity left empty defaults to "INFO" on Create (mirrors
// notification_events.severity's own DEFAULT 'INFO', migration 000004) -
// the real ingest path (services/notification/server.go store) always sets
// it explicitly from a validated event, so an empty Severity only ever
// happens in a test fixture that does not care about it.
type Event struct {
	ID            string
	EventType     string
	SourceService string
	Scope         string
	Severity      string
	ProjectID     *string
	PrincipalID   *string
	OccurredAt    time.Time
	Payload       string
	// FanOutPending marks a PROJECT/OPERATOR scope event whose recipients are
	// not resolved yet: ClaimFanOut hands it to the fan-out worker, and
	// MarkFanOutDone clears it. Only CreateBatch writes it (a resend of an
	// already stored event never re-queues it).
	FanOutPending bool
	// QueuedFor is how long ago the event was stored, by the database's clock.
	// Only ClaimFanOut fills it.
	QueuedFor time.Duration
}

const defaultSeverity = "INFO"

// EventOutcome reports what CreateBatch did with one event of its batch.
type EventOutcome int

const (
	// EventStored: the event was newly stored.
	EventStored EventOutcome = iota
	// EventDuplicate: the event's ID was already stored (a resend, or a
	// repeat within the same batch) - nothing new was written.
	EventDuplicate
	// EventDropped: the event belongs to a project whose notifications the
	// Project deletion cascade already removed (deleted_projects), so it was
	// not stored. A dropped event must not be fanned out or notified.
	EventDropped
)

type EventRepository struct {
	db querier
}

func NewEventRepository(db querier) *EventRepository {
	return &EventRepository{db: db}
}

// CreateBatch inserts many notification_events rows in one round trip - a
// single PublishEvents call already receives all its events together, so
// storing them with N sequential single-row INSERTs cost ~73x a single
// event's latency for 100 events, not ~1x
// (the loadtest-notification-worker-publishevents record (git history)). It
// returns a slice parallel to events reporting, per event, whether it was a
// duplicate rather than newly stored: either of an already-committed row
// from an earlier call (notification-worker resends under the same ULID
// at-least-once, design doc 3.2節: "同じIDの再送は無視する"), or - since a
// multi-row INSERT can itself carry the same ID twice - of an earlier event
// in this same call. Only the first occurrence of a repeated ID within one
// call is actually stored; ON CONFLICT DO NOTHING silently skips the rest,
// so every occurrence but the first is reported as a duplicate. A
// non-duplicate database error fails the whole batch, matching the
// single-row Create it replaces.
func (r *EventRepository) CreateBatch(ctx context.Context, events []Event) ([]EventOutcome, error) {
	if len(events) == 0 {
		return nil, nil
	}
	ids := make([]string, len(events))
	eventTypes := make([]string, len(events))
	sourceServices := make([]string, len(events))
	scopes := make([]string, len(events))
	projectIDs := make([]*string, len(events))
	principalIDs := make([]*string, len(events))
	occurredAts := make([]time.Time, len(events))
	payloads := make([]string, len(events))
	severities := make([]string, len(events))
	fanOutPending := make([]bool, len(events))
	for i, e := range events {
		severity := e.Severity
		if severity == "" {
			severity = defaultSeverity
		}
		ids[i] = e.ID
		eventTypes[i] = e.EventType
		sourceServices[i] = e.SourceService
		scopes[i] = e.Scope
		projectIDs[i] = e.ProjectID
		principalIDs[i] = e.PrincipalID
		occurredAts[i] = e.OccurredAt
		payloads[i] = e.Payload
		severities[i] = severity
		fanOutPending[i] = e.FanOutPending
	}

	rows, err := r.db.Query(ctx,
		`WITH candidates AS (
		   SELECT id, event_type, source_service, scope, project_id, principal_id, occurred_at, payload::jsonb AS payload, severity, fanout_pending
		   FROM unnest($1::text[], $2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::timestamptz[], $8::text[], $9::text[], $10::boolean[])
		     AS t(id, event_type, source_service, scope, project_id, principal_id, occurred_at, payload, severity, fanout_pending)
		 ), dropped AS (
		   SELECT c.id FROM candidates c JOIN deleted_projects d ON d.project_id = c.project_id
		 ), inserted AS (
		   INSERT INTO notification_events
		     (id, event_type, source_service, scope, project_id, principal_id, occurred_at, payload, severity, fanout_pending)
		   SELECT id, event_type, source_service, scope, project_id, principal_id, occurred_at, payload, severity, fanout_pending
		   FROM candidates
		   WHERE id NOT IN (SELECT id FROM dropped)
		   ON CONFLICT (id) DO NOTHING
		   RETURNING id
		 )
		 SELECT id, true AS was_dropped FROM dropped
		 UNION ALL
		 SELECT id, false AS was_dropped FROM inserted`,
		ids, eventTypes, sourceServices, scopes, projectIDs, principalIDs, occurredAts, payloads, severities, fanOutPending,
	)
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: create batch: %w", err)
	}
	defer rows.Close()

	inserted := make(map[string]bool, len(events))
	dropped := make(map[string]bool)
	for rows.Next() {
		var id string
		var wasDropped bool
		if err := rows.Scan(&id, &wasDropped); err != nil {
			return nil, fmt.Errorf("notificationrepo: create batch: scan id: %w", err)
		}
		if wasDropped {
			dropped[id] = true
		} else {
			inserted[id] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notificationrepo: create batch: %w", err)
	}

	claimed := make(map[string]bool, len(inserted))
	outcomes := make([]EventOutcome, len(events))
	for i, id := range ids {
		if dropped[id] {
			outcomes[i] = EventDropped
			continue
		}
		if inserted[id] && !claimed[id] {
			claimed[id] = true
			outcomes[i] = EventStored
			continue
		}
		outcomes[i] = EventDuplicate
	}
	return outcomes, nil
}

// ClaimFanOut hands the fan-out worker up to limit events whose recipients are
// not resolved yet (fanout_pending), oldest first, and holds each for lease so
// no other worker (or the next tick of this one) takes it meanwhile. A worker
// that dies mid-way simply lets the lease run out, after which the event is
// claimed again; AddRecipients is idempotent, so the retry converges. The
// claim is a single UPDATE ... FOR UPDATE SKIP LOCKED, so concurrent workers
// never block each other or receive the same event.
func (r *EventRepository) ClaimFanOut(ctx context.Context, limit int, lease time.Duration) ([]Event, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := r.db.Query(ctx,
		`WITH due AS (
		   SELECT id FROM notification_events
		   WHERE fanout_pending AND (fanout_lease_until IS NULL OR fanout_lease_until < now())
		   ORDER BY occurred_at, id
		   LIMIT $1
		   FOR UPDATE SKIP LOCKED
		 )
		 UPDATE notification_events e
		 SET fanout_lease_until = now() + make_interval(secs => $2)
		 FROM due
		 WHERE e.id = due.id
		 RETURNING e.id, e.event_type, e.source_service, e.scope, e.severity, e.project_id, e.principal_id, e.occurred_at, e.payload::text,
		   EXTRACT(EPOCH FROM now() - e.stored_at)::float8`,
		limit, lease.Seconds(),
	)
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: claim fan-out: %w", err)
	}
	defer rows.Close()

	var claimed []Event
	for rows.Next() {
		e := Event{FanOutPending: true}
		var queuedSeconds float64
		if err := rows.Scan(&e.ID, &e.EventType, &e.SourceService, &e.Scope, &e.Severity, &e.ProjectID, &e.PrincipalID, &e.OccurredAt, &e.Payload, &queuedSeconds); err != nil {
			return nil, fmt.Errorf("notificationrepo: claim fan-out: scan: %w", err)
		}
		e.QueuedFor = time.Duration(queuedSeconds * float64(time.Second))
		claimed = append(claimed, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("notificationrepo: claim fan-out: %w", err)
	}
	// RETURNING does not preserve the CTE's ORDER BY.
	sort.Slice(claimed, func(i, j int) bool {
		if !claimed[i].OccurredAt.Equal(claimed[j].OccurredAt) {
			return claimed[i].OccurredAt.Before(claimed[j].OccurredAt)
		}
		return claimed[i].ID < claimed[j].ID
	})
	return claimed, nil
}

// MarkFanOutDone takes eventID out of the fan-out queue once its recipients
// are persisted. An event that no longer exists (the Project deletion cascade
// removed it) is not an error: there is nothing left to mark.
func (r *EventRepository) MarkFanOutDone(ctx context.Context, eventID string) error {
	if _, err := r.db.Exec(ctx,
		`UPDATE notification_events SET fanout_pending = false, fanout_lease_until = NULL WHERE id = $1`,
		eventID,
	); err != nil {
		return fmt.Errorf("notificationrepo: mark fan-out done: %w", err)
	}
	return nil
}

// MarkFanOutFailed takes eventID out of the fan-out queue without its
// recipients, for a failure no retry can fix, and keeps when and why. Setting
// fanout_pending again requeues it. A missing event is not an error.
func (r *EventRepository) MarkFanOutFailed(ctx context.Context, eventID, reason string) error {
	if _, err := r.db.Exec(ctx,
		`UPDATE notification_events
		 SET fanout_pending = false, fanout_lease_until = NULL, fanout_failed_at = now(), fanout_failure = $2
		 WHERE id = $1`,
		eventID, reason,
	); err != nil {
		return fmt.Errorf("notificationrepo: mark fan-out failed: %w", err)
	}
	return nil
}

// DeleteByProjectID removes every notification_events row for projectID (read
// or unread) together with its notification_recipients and notification_reads
// rows, and returns how many events it removed (ADR-0074: Project deletion
// cascade). Events with no project_id (GLOBAL/OPERATOR/PRINCIPAL) never match.
//
// One statement, so it is atomic without a caller-managed transaction: the
// foreign keys on the two child tables are checked at the end of the
// statement, by which point the data-modifying CTEs have already removed the
// referencing rows. Idempotent - a second call finds nothing and returns
// (0, nil), which is what lets the cascade driver's retry double as its poll.
//
// The same statement records projectID in deleted_projects, after which
// CreateBatch drops that project's events instead of storing them: an ingest
// still in flight when the cascade ran, or a sender's resend of a batch whose
// fan-out failed after this delete, would otherwise resurrect the notifications
// just removed. The window that remains is one CreateBatch statement that read
// deleted_projects before this one committed and itself commits after this
// statement's snapshot - narrow, and closed by any re-run of OnProjectDeleted.
func (r *EventRepository) DeleteByProjectID(ctx context.Context, projectID string) (int64, error) {
	var lastErr error
	for range deleteAttempts {
		deleted, err := r.deleteByProjectID(ctx, projectID)
		if err == nil {
			return deleted, nil
		}
		if !isForeignKeyViolation(err) {
			return 0, err
		}
		lastErr = err
	}
	return 0, lastErr
}

// deleteAttempts bounds DeleteByProjectID's retry of a foreign-key violation.
// The statement's child-table deletes read one snapshot, so a fan-out
// (notification_recipients) or MarkAsRead (notification_reads) insert that was
// in flight, then committed while the delete waited for that event's row lock,
// is invisible to it and trips the end-of-statement foreign-key check. The next
// attempt starts from a fresh snapshot that sees the committed row; one retry
// is enough unless another insert lands in the same instant again.
const deleteAttempts = 3

func (r *EventRepository) deleteByProjectID(ctx context.Context, projectID string) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		WITH tombstone AS (
			INSERT INTO deleted_projects (project_id) VALUES ($1) ON CONFLICT DO NOTHING
		), doomed AS (
			SELECT id FROM notification_events WHERE project_id = $1
		), deleted_reads AS (
			DELETE FROM notification_reads WHERE notification_event_id IN (SELECT id FROM doomed)
		), deleted_recipients AS (
			DELETE FROM notification_recipients WHERE notification_event_id IN (SELECT id FROM doomed)
		), deleted_destinations AS (
			-- The Project's destinations hold a sealed webhook URL and must not
			-- outlive it. Their deliveries, and the deliveries of the doomed
			-- events, go with them through ON DELETE CASCADE (ADR-0135).
			DELETE FROM notification_destinations WHERE scope = 'PROJECT' AND project_id = $1
		)
		DELETE FROM notification_events WHERE id IN (SELECT id FROM doomed)`,
		projectID)
	if err != nil {
		return 0, fmt.Errorf("notificationrepo: delete by project id: %w", err)
	}
	return tag.RowsAffected(), nil
}

// DeleteStoredBefore removes up to limit events stored before cutoff, oldest
// first, with their recipients, reads and deliveries, and returns how many
// events it removed (CF-37: notifications are not kept for ever). It goes by
// stored_at, not the sender's occurred_at, so a late or wrong source clock
// cannot shorten how long a notification is kept.
func (r *EventRepository) DeleteStoredBefore(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	var lastErr error
	for range deleteAttempts {
		tag, err := r.db.Exec(ctx, `
			WITH doomed AS (
				SELECT id FROM notification_events WHERE stored_at < $1 ORDER BY stored_at LIMIT $2
			), deleted_reads AS (
				DELETE FROM notification_reads WHERE notification_event_id IN (SELECT id FROM doomed)
			), deleted_recipients AS (
				DELETE FROM notification_recipients WHERE notification_event_id IN (SELECT id FROM doomed)
			)
			DELETE FROM notification_events WHERE id IN (SELECT id FROM doomed)`,
			cutoff, limit)
		if err == nil {
			return tag.RowsAffected(), nil
		}
		// Same race as DeleteByProjectID: a read or recipient committed while
		// this statement waited is seen by the next attempt.
		if !isForeignKeyViolation(err) {
			return 0, fmt.Errorf("notificationrepo: delete old events: %w", err)
		}
		lastErr = err
	}
	return 0, fmt.Errorf("notificationrepo: delete old events: %w", lastErr)
}

// Notify issues a Postgres NOTIFY on ListenChannel with recipientID as the
// payload, waking any notification-admin replica's local WatchNotifications
// stream for that recipient (design doc 6章). It is best-effort: this
// repository is not the source of truth for delivery, notification_events
// is - so notification-worker logs rather than fails its caller's write when
// this errors (a dropped notify only delays real-time push; the recipient's
// next ListNotifications/reconnect still sees the event).
func (r *EventRepository) Notify(ctx context.Context, recipientID string) error {
	if _, err := r.db.Exec(ctx, "SELECT pg_notify($1, $2)", ListenChannel, recipientID); err != nil {
		return fmt.Errorf("notificationrepo: notify: %w", err)
	}
	return nil
}

// NotifyBatch issues one Postgres NOTIFY per entry of recipientIDs on
// ListenChannel, all within a single round trip. FanOutService.FanOut
// resolves a PROJECT/OPERATOR event's recipients all at once and previously
// called Notify once per recipient in a loop - the same per-recipient round
// trip cost CreateBatch's doc comment describes for the pre-batch per-event
// INSERT loop (the loadtest-notification-worker-publishevents record (git history)'s
// Resolution section identifies this as the remaining marginal cost after
// that fix). Unlike CreateBatch, a failure here is all-or-nothing: pg_notify
// has no per-row failure mode within one statement, so recipientIDs either
// all get woken or none do - still fine for the caller's best-effort
// semantics (notification_events, not the NOTIFY channel, is the source of
// truth). recipientIDs may be empty (FanOut still calls this when it
// resolved zero recipients), in which case this is a no-op.
func (r *EventRepository) NotifyBatch(ctx context.Context, recipientIDs []string) error {
	if len(recipientIDs) == 0 {
		return nil
	}
	if _, err := r.db.Exec(ctx,
		"SELECT pg_notify($1, recipient_id) FROM unnest($2::text[]) AS recipient_id",
		ListenChannel, recipientIDs,
	); err != nil {
		return fmt.Errorf("notificationrepo: notify batch: %w", err)
	}
	return nil
}
