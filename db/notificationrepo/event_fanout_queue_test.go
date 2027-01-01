package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func pendingProjectEvent(id, projectID string, occurredAt time.Time) notificationrepo.Event {
	return notificationrepo.Event{
		ID:            id,
		EventType:     "build.succeeded",
		SourceService: "build",
		Scope:         "PROJECT",
		ProjectID:     &projectID,
		OccurredAt:    occurredAt,
		Payload:       `{}`,
		FanOutPending: true,
	}
}

func claimedIDs(claimed []notificationrepo.Event) []string {
	ids := make([]string, len(claimed))
	for i, c := range claimed {
		ids[i] = c.ID
	}
	return ids
}

func TestEventRepository_ClaimFanOutReturnsOnlyPendingEventsOldestFirst(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	notPending := pendingProjectEvent("e-done", "proj-1", base)
	notPending.FanOutPending = false
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{
		pendingProjectEvent("e-new", "proj-1", base.Add(2*time.Minute)),
		pendingProjectEvent("e-old", "proj-1", base.Add(time.Minute)),
		notPending,
	}); err != nil {
		t.Fatalf("create batch: %v", err)
	}

	// Act
	claimed, err := events.ClaimFanOut(ctx, 10, time.Minute)

	// Assert
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	got := claimedIDs(claimed)
	if len(got) != 2 || got[0] != "e-old" || got[1] != "e-new" {
		t.Fatalf("claimed %v, want [e-old e-new]", got)
	}
	if claimed[0].ProjectID == nil || *claimed[0].ProjectID != "proj-1" || claimed[0].SourceService != "build" || claimed[0].Scope != "PROJECT" {
		t.Fatalf("claimed event lost its fields: %+v", claimed[0])
	}
}

func TestEventRepository_ClaimFanOutReportsHowLongTheEventHasBeenQueued(t *testing.T) {
	// Arrange: the sender's clock (occurred_at) says nothing about the wait.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	old := time.Now().UTC().Add(-72 * time.Hour)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{
		pendingProjectEvent("e-now", "proj-1", old),
		pendingProjectEvent("e-waiting", "proj-1", old),
	}); err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_events SET stored_at = now() - interval '25 hours' WHERE id = 'e-waiting'`); err != nil {
		t.Fatalf("age the event: %v", err)
	}

	// Act
	claimed, err := events.ClaimFanOut(ctx, 10, time.Minute)

	// Assert
	if err != nil || len(claimed) != 2 {
		t.Fatalf("claim = %v, %v, want both events", claimed, err)
	}
	queued := map[string]time.Duration{}
	for _, e := range claimed {
		queued[e.ID] = e.QueuedFor
	}
	if got := queued["e-now"]; got < 0 || got > time.Minute {
		t.Errorf("e-now queued for %s, want about 0", got)
	}
	if got := queued["e-waiting"]; got < 25*time.Hour || got > 25*time.Hour+time.Minute {
		t.Errorf("e-waiting queued for %s, want about 25h", got)
	}
}

func TestEventRepository_ClaimFanOutHonoursTheLimit(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{
		pendingProjectEvent("e1", "proj-1", base),
		pendingProjectEvent("e2", "proj-1", base.Add(time.Second)),
		pendingProjectEvent("e3", "proj-1", base.Add(2*time.Second)),
	}); err != nil {
		t.Fatalf("create batch: %v", err)
	}

	claimed, err := events.ClaimFanOut(ctx, 2, time.Minute)

	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(claimed) != 2 {
		t.Fatalf("claimed %d events, want 2", len(claimed))
	}
}

func TestEventRepository_ClaimedEventIsNotClaimedAgainUntilItsLeaseExpires(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{pendingProjectEvent("e1", "proj-1", time.Now().UTC())}); err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if first, err := events.ClaimFanOut(ctx, 10, time.Hour); err != nil || len(first) != 1 {
		t.Fatalf("first claim = %v, %v, want one event", first, err)
	}

	// Act
	second, err := events.ClaimFanOut(ctx, 10, time.Hour)

	// Assert: another worker (or this one) must not process an event whose
	// lease is still held.
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if len(second) != 0 {
		t.Fatalf("second claim returned %v while the lease was held", claimedIDs(second))
	}
}

func TestEventRepository_ExpiredLeaseLetsAnotherWorkerRetryTheEvent(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{pendingProjectEvent("e1", "proj-1", time.Now().UTC())}); err != nil {
		t.Fatalf("create batch: %v", err)
	}
	// A worker claims with a lease that has already run out (it crashed).
	if _, err := events.ClaimFanOut(ctx, 10, -time.Second); err != nil {
		t.Fatalf("first claim: %v", err)
	}

	retried, err := events.ClaimFanOut(ctx, 10, time.Minute)

	if err != nil {
		t.Fatalf("retry claim: %v", err)
	}
	if got := claimedIDs(retried); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("retry claimed %v, want [e1]", got)
	}
}

func TestEventRepository_MarkFanOutDoneRemovesTheEventFromTheQueue(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{pendingProjectEvent("e1", "proj-1", time.Now().UTC())}); err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if _, err := events.ClaimFanOut(ctx, 10, -time.Second); err != nil {
		t.Fatalf("claim: %v", err)
	}

	if err := events.MarkFanOutDone(ctx, "e1"); err != nil {
		t.Fatalf("mark done: %v", err)
	}

	left, err := events.ClaimFanOut(ctx, 10, time.Minute)
	if err != nil {
		t.Fatalf("claim after done: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("done event was claimed again: %v", claimedIDs(left))
	}
}

func TestEventRepository_ADuplicateResendDoesNotRequeueADoneEvent(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	event := pendingProjectEvent("e1", "proj-1", time.Now().UTC())
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{event}); err != nil {
		t.Fatalf("create batch: %v", err)
	}
	if _, err := events.ClaimFanOut(ctx, 10, -time.Second); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := events.MarkFanOutDone(ctx, "e1"); err != nil {
		t.Fatalf("mark done: %v", err)
	}

	outcomes, err := events.CreateBatch(ctx, []notificationrepo.Event{event})

	if err != nil || outcomes[0] != notificationrepo.EventDuplicate {
		t.Fatalf("resend = %v, %v, want a duplicate", outcomes, err)
	}
	left, err := events.ClaimFanOut(ctx, 10, time.Minute)
	if err != nil || len(left) != 0 {
		t.Fatalf("resend requeued the event: %v, %v", claimedIDs(left), err)
	}
}

func TestEventRepository_MarkFanOutFailedTakesTheEventOutOfTheQueueAndKeepsTheReason(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{pendingProjectEvent("e-bad", "proj-1", base)}); err != nil {
		t.Fatalf("create batch: %v", err)
	}
	// A zero lease would make the event claimable again at once if it stayed pending.
	if _, err := events.ClaimFanOut(ctx, 10, 0); err != nil {
		t.Fatalf("claim: %v", err)
	}

	// Act
	if err := events.MarkFanOutFailed(ctx, "e-bad", "unknown permission key"); err != nil {
		t.Fatalf("mark failed: %v", err)
	}

	// Assert
	claimed, err := events.ClaimFanOut(ctx, 10, time.Minute)
	if err != nil || len(claimed) != 0 {
		t.Fatalf("claimed %v, %v, want nothing", claimedIDs(claimed), err)
	}
	var reason string
	var failedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT fanout_failure, fanout_failed_at FROM notification_events WHERE id = $1`, "e-bad").Scan(&reason, &failedAt); err != nil {
		t.Fatalf("select: %v", err)
	}
	if reason != "unknown permission key" || failedAt == nil {
		t.Fatalf("reason = %q, failed at = %v", reason, failedAt)
	}
}
