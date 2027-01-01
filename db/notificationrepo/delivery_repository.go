package notificationrepo

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DeliveryRepository writes notification_deliveries rows: one per (event,
// destination) pair the event is to be sent to (ADR-0135 Decision 6).
type DeliveryRepository struct {
	db querier
}

func NewDeliveryRepository(db querier) *DeliveryRepository {
	return &DeliveryRepository{db: db}
}

// EnqueueForEvent creates a PENDING delivery, due at dueAt, for every enabled
// destination the stored event should reach, and returns how many it created.
//
// Routing (ADR-0135 Decision 2): a PLATFORM destination takes OPERATOR-scope
// events; a PROJECT destination takes PROJECT-scope events of its own project;
// PRINCIPAL and GLOBAL events are never sent to a destination. A destination's
// event_type_prefixes (empty = all) and min_severity narrow that further.
//
// It is idempotent - a pair already queued is skipped - so a retried fan-out
// never fails or double-sends. An event that no longer exists (the Project
// deletion cascade removed it after fan-out resolved) yields (0, nil), the
// same way AddRecipients treats it. Passing a pgx.Tx as the querier makes the
// enqueue atomic with the recipient fan-out.
func (r *DeliveryRepository) EnqueueForEvent(ctx context.Context, eventID string, dueAt time.Time) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		INSERT INTO notification_deliveries (notification_event_id, destination_id, next_attempt_at)
		SELECT e.id, d.id, $2
		FROM notification_events e
		JOIN notification_destinations d ON d.enabled AND (
			(e.scope = 'OPERATOR' AND d.scope = 'PLATFORM')
			OR (e.scope = 'PROJECT' AND d.scope = 'PROJECT' AND d.project_id = e.project_id))
		WHERE e.id = $1
		  AND `+severityRankSQL("e.severity")+` >= `+severityRankSQL("d.min_severity")+`
		  AND (cardinality(d.event_type_prefixes) = 0
		       OR EXISTS (SELECT 1 FROM unnest(d.event_type_prefixes) AS p WHERE starts_with(e.event_type, p)))
		ON CONFLICT DO NOTHING`,
		eventID, dueAt)
	if isForeignKeyViolation(err) {
		// The event was deleted between the SELECT and the INSERT.
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("notificationrepo: enqueue deliveries: %w", err)
	}
	return tag.RowsAffected(), nil
}

// severityRankSQL orders the severity text column (INFO < WARNING < ERROR), which
// plain text comparison cannot.
func severityRankSQL(column string) string {
	return `(CASE ` + column + ` WHEN 'ERROR' THEN 3 WHEN 'WARNING' THEN 2 ELSE 1 END)`
}

// DueDelivery is one claimed delivery with the event and destination it needs to be sent.
type DueDelivery struct {
	EventID       string
	Attempts      int
	EventType     string
	Severity      string
	SourceService string
	ProjectID     *string
	Payload       string
	Destination   Destination
}

// prefixedDestinationColumns is destinationColumns qualified with the destination alias "d".
var prefixedDestinationColumns = "d." + strings.ReplaceAll(strings.Join(strings.Fields(destinationColumns), " "), ", ", ", d.")

// ClaimDue takes up to limit PENDING deliveries that are due at now and whose enabled
// destination has not been sent to within minInterval (ADR-0135 Decision 6: about one
// message per second per destination), at most one per destination per call. A claimed
// delivery is pushed out by lease, so a worker that dies without reporting leaves it to be
// claimed again after the lease; it is not marked sent. Several workers may call it at
// once: the conditional UPDATEs re-check under READ COMMITTED, so one delivery goes to one
// worker.
func (r *DeliveryRepository) ClaimDue(ctx context.Context, now time.Time, limit int, minInterval, lease time.Duration) ([]DueDelivery, error) {
	rows, err := r.db.Query(ctx, `
		WITH due AS (
			SELECT DISTINCT ON (dl.destination_id) dl.notification_event_id, dl.destination_id
			FROM notification_deliveries dl
			JOIN notification_destinations d ON d.id = dl.destination_id
			WHERE dl.state = 'PENDING' AND dl.next_attempt_at <= $1 AND d.enabled
			  AND (d.last_sent_at IS NULL OR d.last_sent_at <= $1 - $3::interval)
			ORDER BY dl.destination_id, dl.next_attempt_at, dl.notification_event_id
			LIMIT $2
		), gate AS (
			UPDATE notification_destinations d SET last_sent_at = $1
			WHERE d.id IN (SELECT destination_id FROM due)
			  AND (d.last_sent_at IS NULL OR d.last_sent_at <= $1 - $3::interval)
			RETURNING d.id
		), claimed AS (
			UPDATE notification_deliveries dl SET next_attempt_at = $1 + $4::interval, update_time = $1
			FROM due
			WHERE dl.notification_event_id = due.notification_event_id AND dl.destination_id = due.destination_id
			  AND dl.destination_id IN (SELECT id FROM gate)
			  AND dl.state = 'PENDING' AND dl.next_attempt_at <= $1
			RETURNING dl.notification_event_id, dl.destination_id, dl.attempts
		)
		SELECT c.notification_event_id, c.attempts, e.event_type, e.severity, e.source_service, e.project_id, e.payload::text,
		       `+prefixedDestinationColumns+`
		FROM claimed c
		JOIN notification_events e ON e.id = c.notification_event_id
		JOIN notification_destinations d ON d.id = c.destination_id
		ORDER BY c.notification_event_id`,
		now, limit, minInterval, lease)
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: claim due deliveries: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DueDelivery, error) {
		var d DueDelivery
		targets := append([]any{&d.EventID, &d.Attempts, &d.EventType, &d.Severity, &d.SourceService, &d.ProjectID, &d.Payload},
			destinationScanTargets(&d.Destination)...)
		return d, row.Scan(targets...)
	})
	if err != nil {
		return nil, fmt.Errorf("notificationrepo: scan due deliveries: %w", err)
	}
	return out, nil
}

// MarkDelivered closes a delivery as DELIVERED and clears its destination's failure streak.
func (r *DeliveryRepository) MarkDelivered(ctx context.Context, eventID, destinationID string, status int) error {
	if _, err := r.db.Exec(ctx, `
		WITH d AS (
			UPDATE notification_deliveries SET state = 'DELIVERED', attempts = attempts + 1,
			       last_status = $3, last_error = '', update_time = now()
			WHERE notification_event_id = $1 AND destination_id = $2
			RETURNING destination_id
		)
		UPDATE notification_destinations SET consecutive_failures = 0 WHERE id IN (SELECT destination_id FROM d)`,
		eventID, destinationID, status); err != nil {
		return fmt.Errorf("notificationrepo: mark delivered: %w", err)
	}
	return nil
}

// MarkRetry records a failed attempt and keeps the delivery PENDING until next.
func (r *DeliveryRepository) MarkRetry(ctx context.Context, eventID, destinationID string, status int, reason string, next time.Time) error {
	if _, err := r.db.Exec(ctx, `
		UPDATE notification_deliveries SET attempts = attempts + 1, last_status = NULLIF($3, 0),
		       last_error = $4, next_attempt_at = $5, update_time = now()
		WHERE notification_event_id = $1 AND destination_id = $2`,
		eventID, destinationID, status, reason, next); err != nil {
		return fmt.Errorf("notificationrepo: mark retry: %w", err)
	}
	return nil
}

// MarkFailed gives up on a delivery (FAILED) and counts it against the destination. When the
// destination's consecutive failed deliveries reach disableAfter, the destination is
// switched off with disabledReason and MarkFailed reports true (the caller tells its owner).
func (r *DeliveryRepository) MarkFailed(ctx context.Context, eventID, destinationID string, status int, reason string, disableAfter int, disabledReason string) (bool, error) {
	var disabled bool
	err := r.db.QueryRow(ctx, `
		WITH d AS (
			UPDATE notification_deliveries SET state = 'FAILED', attempts = attempts + 1,
			       last_status = NULLIF($3, 0), last_error = $4, update_time = now()
			WHERE notification_event_id = $1 AND destination_id = $2
			RETURNING destination_id
		), n AS (
			UPDATE notification_destinations SET consecutive_failures = consecutive_failures + 1, update_time = now(),
			       enabled = CASE WHEN enabled AND consecutive_failures + 1 >= $5 THEN false ELSE enabled END,
			       disabled_reason = CASE WHEN enabled AND consecutive_failures + 1 >= $5 THEN $6 ELSE disabled_reason END
			WHERE id IN (SELECT destination_id FROM d)
			RETURNING (NOT enabled AND consecutive_failures = $5) AS newly_disabled
		)
		SELECT COALESCE((SELECT newly_disabled FROM n), false)`,
		eventID, destinationID, status, reason, disableAfter, disabledReason).Scan(&disabled)
	if err != nil {
		return false, fmt.Errorf("notificationrepo: mark failed: %w", err)
	}
	return disabled, nil
}

// FailForDisabledDestinations closes the PENDING deliveries of destinations that were
// switched off, and returns how many it closed.
func (r *DeliveryRepository) FailForDisabledDestinations(ctx context.Context) (int64, error) {
	tag, err := r.db.Exec(ctx, `
		UPDATE notification_deliveries dl SET state = 'FAILED', last_error = 'the destination is disabled', update_time = now()
		FROM notification_destinations d
		WHERE d.id = dl.destination_id AND NOT d.enabled AND dl.state = 'PENDING'`)
	if err != nil {
		return 0, fmt.Errorf("notificationrepo: fail deliveries of disabled destinations: %w", err)
	}
	return tag.RowsAffected(), nil
}

// DeleteOlderThan removes deliveries created before cutoff (ADR-0135 Decision 6: 30 days).
func (r *DeliveryRepository) DeleteOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := r.db.Exec(ctx, `DELETE FROM notification_deliveries WHERE create_time < $1`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("notificationrepo: delete old deliveries: %w", err)
	}
	return tag.RowsAffected(), nil
}
