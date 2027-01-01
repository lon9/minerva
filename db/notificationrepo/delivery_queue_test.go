package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

type queueFixture struct {
	pool       *pgxpool.Pool
	events     *notificationrepo.EventRepository
	dests      *notificationrepo.DestinationRepository
	deliveries *notificationrepo.DeliveryRepository
}

func newQueueFixture(t *testing.T) queueFixture {
	t.Helper()
	pool := dbtest.NewPostgres(t)
	return queueFixture{
		pool:       pool,
		events:     notificationrepo.NewEventRepository(pool),
		dests:      notificationrepo.NewDestinationRepository(pool),
		deliveries: notificationrepo.NewDeliveryRepository(pool),
	}
}

// seedQueued stores a project event and a destination and queues the delivery as due at dueAt.
func (f queueFixture) seedQueued(t *testing.T, eventID, destID string, dueAt time.Time) {
	t.Helper()
	ctx := context.Background()
	project := "p-" + destID // one project per destination, so an event reaches only its own
	seedProjectEvent(t, ctx, f.events, eventID, project)
	if _, err := f.dests.Get(ctx, destID); err != nil {
		if err := f.dests.Create(ctx, newDestination(destID, "PROJECT", strPtr(project), "n-"+destID)); err != nil {
			t.Fatalf("create destination: %v", err)
		}
	}
	if _, err := f.deliveries.EnqueueForEvent(ctx, eventID, dueAt); err != nil {
		t.Fatalf("enqueue: %v", err)
	}
}

func (f queueFixture) deliveryState(t *testing.T, eventID, destID string) (state string, attempts int, lastError string) {
	t.Helper()
	err := f.pool.QueryRow(context.Background(),
		`SELECT state, attempts, last_error FROM notification_deliveries WHERE notification_event_id=$1 AND destination_id=$2`,
		eventID, destID).Scan(&state, &attempts, &lastError)
	if err != nil {
		t.Fatalf("read delivery: %v", err)
	}
	return state, attempts, lastError
}

func TestDeliveryRepository_ClaimDueReturnsTheEventAndDestinationOnce(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now.Add(-time.Second))

	// Act
	first, err := f.deliveries.ClaimDue(ctx, now, 10, time.Second, time.Minute)
	second, err2 := f.deliveries.ClaimDue(ctx, now, 10, time.Second, time.Minute)

	// Assert
	if err != nil || err2 != nil {
		t.Fatalf("claim: %v / %v", err, err2)
	}
	if len(first) != 1 || first[0].EventID != "e1" || first[0].Destination.ID != "d1" || first[0].EventType == "" {
		t.Fatalf("first claim = %+v, want the e1/d1 delivery with its event and destination", first)
	}
	if len(second) != 0 {
		t.Fatalf("second claim = %+v, want nothing (the first claim holds the lease)", second)
	}
}

func TestDeliveryRepository_ClaimDueSkipsNotYetDueAndDisabledDestinations(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e-future", "d-future", now.Add(time.Hour))
	f.seedQueued(t, "e-off", "d-off", now.Add(-time.Second))
	off, err := f.dests.Get(ctx, "d-off")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	off.Enabled = false
	if err := updateDestinationCurrent(ctx, f.dests, off); err != nil {
		t.Fatalf("disable: %v", err)
	}

	// Act
	got, err := f.deliveries.ClaimDue(ctx, now, 10, time.Second, time.Minute)

	// Assert
	if err != nil || len(got) != 0 {
		t.Fatalf("claim = %+v, %v; want nothing", got, err)
	}
}

func TestDeliveryRepository_ClaimDueSendsOnePerDestinationPerInterval(t *testing.T) {
	// Arrange: two events for the same destination, both due.
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now.Add(-2*time.Second))
	f.seedQueued(t, "e2", "d1", now.Add(-time.Second))

	// Act
	first, err := f.deliveries.ClaimDue(ctx, now, 10, time.Second, time.Minute)
	tooSoon, err2 := f.deliveries.ClaimDue(ctx, now.Add(500*time.Millisecond), 10, time.Second, time.Minute)
	later, err3 := f.deliveries.ClaimDue(ctx, now.Add(2*time.Second), 10, time.Second, time.Minute)

	// Assert
	if err != nil || err2 != nil || err3 != nil {
		t.Fatalf("claim errors: %v %v %v", err, err2, err3)
	}
	if len(first) != 1 || first[0].EventID != "e1" {
		t.Fatalf("first = %+v, want only the oldest delivery (e1)", first)
	}
	if len(tooSoon) != 0 {
		t.Fatalf("within the interval = %+v, want nothing", tooSoon)
	}
	if len(later) != 1 || later[0].EventID != "e2" {
		t.Fatalf("after the interval = %+v, want e2", later)
	}
}

func TestDeliveryRepository_ClaimDueReclaimsAfterTheLeaseExpires(t *testing.T) {
	// Arrange: a worker claimed the delivery and died.
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now.Add(-time.Second))
	if _, err := f.deliveries.ClaimDue(ctx, now, 10, time.Second, time.Minute); err != nil {
		t.Fatalf("claim: %v", err)
	}

	// Act
	got, err := f.deliveries.ClaimDue(ctx, now.Add(2*time.Minute), 10, time.Second, time.Minute)

	// Assert
	if err != nil || len(got) != 1 {
		t.Fatalf("claim after lease = %+v, %v; want the delivery back", got, err)
	}
}

func TestDeliveryRepository_MarkDeliveredClosesItAndResetsTheFailureCount(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now)
	if _, err := f.pool.Exec(ctx, `UPDATE notification_destinations SET consecutive_failures = 3 WHERE id='d1'`); err != nil {
		t.Fatalf("seed failures: %v", err)
	}

	// Act
	err := f.deliveries.MarkDelivered(ctx, "e1", "d1", 204)

	// Assert
	if err != nil {
		t.Fatalf("mark delivered: %v", err)
	}
	state, attempts, _ := f.deliveryState(t, "e1", "d1")
	if state != "DELIVERED" || attempts != 1 {
		t.Fatalf("state = %s attempts = %d, want DELIVERED/1", state, attempts)
	}
	d, _ := f.dests.Get(ctx, "d1")
	if d.ConsecutiveFailures != 0 {
		t.Fatalf("consecutive failures = %d, want reset to 0", d.ConsecutiveFailures)
	}
}

func TestDeliveryRepository_MarkRetryKeepsItPendingForLater(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now)
	next := now.Add(time.Minute)

	// Act
	err := f.deliveries.MarkRetry(ctx, "e1", "d1", 502, "the destination returned HTTP 502", next)

	// Assert
	if err != nil {
		t.Fatalf("mark retry: %v", err)
	}
	state, attempts, lastErr := f.deliveryState(t, "e1", "d1")
	if state != "PENDING" || attempts != 1 || lastErr == "" {
		t.Fatalf("state=%s attempts=%d err=%q, want PENDING/1 with the error", state, attempts, lastErr)
	}
	if got, _ := f.deliveries.ClaimDue(ctx, now, 10, 0, time.Minute); len(got) != 0 {
		t.Fatalf("claimed before the retry time: %+v", got)
	}
	if got, _ := f.deliveries.ClaimDue(ctx, next.Add(time.Second), 10, 0, time.Minute); len(got) != 1 {
		t.Fatalf("not claimed after the retry time: %+v", got)
	}
}

func TestDeliveryRepository_MarkFailedDisablesTheDestinationAtTheThreshold(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now)
	seedProjectEvent(t, ctx, f.events, "e2", "p-d1")
	seedProjectEvent(t, ctx, f.events, "e3", "p-d1")
	for _, e := range []string{"e2", "e3"} {
		if _, err := f.deliveries.EnqueueForEvent(ctx, e, now); err != nil {
			t.Fatalf("enqueue %s: %v", e, err)
		}
	}
	const threshold = 3

	// Act
	var disabled []bool
	for _, e := range []string{"e1", "e2", "e3"} {
		d, err := f.deliveries.MarkFailed(ctx, e, "d1", 404, "the destination returned HTTP 404", threshold, "disabled after repeated failures")
		if err != nil {
			t.Fatalf("mark failed %s: %v", e, err)
		}
		disabled = append(disabled, d)
	}

	// Assert
	if disabled[0] || disabled[1] || !disabled[2] {
		t.Fatalf("disabled flags = %v, want only the third failure to disable", disabled)
	}
	state, _, _ := f.deliveryState(t, "e3", "d1")
	d, _ := f.dests.Get(ctx, "d1")
	if state != "FAILED" || d.Enabled || d.DisabledReason != "disabled after repeated failures" {
		t.Fatalf("state=%s enabled=%v reason=%q", state, d.Enabled, d.DisabledReason)
	}
}

func TestDeliveryRepository_FailForDisabledDestinationsClosesTheirPendingRows(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e1", "d1", now)
	d, _ := f.dests.Get(ctx, "d1")
	d.Enabled = false
	if err := updateDestinationCurrent(ctx, f.dests, d); err != nil {
		t.Fatalf("disable: %v", err)
	}

	// Act
	n, err := f.deliveries.FailForDisabledDestinations(ctx)

	// Assert
	state, _, lastErr := f.deliveryState(t, "e1", "d1")
	if err != nil || n != 1 || state != "FAILED" || lastErr == "" {
		t.Fatalf("n=%d err=%v state=%s lastErr=%q", n, err, state, lastErr)
	}
}

func TestDeliveryRepository_DeleteOlderThanKeepsRecentRows(t *testing.T) {
	// Arrange
	ctx := context.Background()
	f := newQueueFixture(t)
	now := time.Now().UTC()
	f.seedQueued(t, "e-old", "d1", now)
	f.seedQueued(t, "e-new", "d1", now)
	if _, err := f.pool.Exec(ctx, `UPDATE notification_deliveries SET create_time = $1 WHERE notification_event_id='e-old'`, now.Add(-40*24*time.Hour)); err != nil {
		t.Fatalf("age row: %v", err)
	}

	// Act
	n, err := f.deliveries.DeleteOlderThan(ctx, now.Add(-30*24*time.Hour))

	// Assert
	if err != nil || n != 1 {
		t.Fatalf("deleted = %d, %v; want 1", n, err)
	}
	var left int
	_ = f.pool.QueryRow(ctx, `SELECT count(*) FROM notification_deliveries`).Scan(&left)
	if left != 1 {
		t.Fatalf("rows left = %d, want 1", left)
	}
}
