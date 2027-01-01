package notificationrepo_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func projectEvent(id string, projectID *string) notificationrepo.Event {
	scope := "GLOBAL"
	if projectID != nil {
		scope = "PROJECT"
	}
	return notificationrepo.Event{
		ID:            id,
		EventType:     "build.completed",
		SourceService: "build",
		Scope:         scope,
		ProjectID:     projectID,
		OccurredAt:    time.Now().UTC(),
		Payload:       `{}`,
	}
}

func TestEventRepository_DeleteByProjectIDTombstonesTheProjectSoLaterEventsAreDropped(t *testing.T) {
	// Arrange: an ingest that was still in flight when the cascade ran (or a
	// sender's retry of a batch whose fan-out failed after the delete) arrives
	// after the project's notifications are gone. It must not resurrect them.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	doomed, other := "proj-doomed", "proj-other"
	if _, err := events.DeleteByProjectID(ctx, doomed); err != nil {
		t.Fatalf("delete by project id: %v", err)
	}

	// Act
	outcomes, err := events.CreateBatch(ctx, []notificationrepo.Event{
		projectEvent("e-late", &doomed),
		projectEvent("e-other", &other),
		projectEvent("e-global", nil),
	})

	// Assert
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	want := []notificationrepo.EventOutcome{notificationrepo.EventDropped, notificationrepo.EventStored, notificationrepo.EventStored}
	if len(outcomes) != len(want) {
		t.Fatalf("outcomes = %v, want %v", outcomes, want)
	}
	for i := range want {
		if outcomes[i] != want[i] {
			t.Errorf("outcomes[%d] = %v, want %v", i, outcomes[i], want[i])
		}
	}
	var stored int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_events WHERE id = 'e-late'`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("the dropped event was stored: count = %d (err %v)", stored, err)
	}
}

func TestEventRepository_ADroppedEventStaysDroppedWhenResent(t *testing.T) {
	// Arrange: the sender resends the same batch (at-least-once, design doc
	// 3.2節); every resend must be dropped again, never stored on the second try.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	doomed := "proj-doomed"
	if _, err := events.DeleteByProjectID(ctx, doomed); err != nil {
		t.Fatalf("delete by project id: %v", err)
	}
	batch := []notificationrepo.Event{projectEvent("e-late", &doomed)}
	if _, err := events.CreateBatch(ctx, batch); err != nil {
		t.Fatalf("first create batch: %v", err)
	}

	// Act
	outcomes, err := events.CreateBatch(ctx, batch)

	// Assert
	if err != nil {
		t.Fatalf("second create batch: %v", err)
	}
	if len(outcomes) != 1 || outcomes[0] != notificationrepo.EventDropped {
		t.Fatalf("outcomes = %v, want [EventDropped]", outcomes)
	}
}

func TestRecipientRepository_AddRecipientsIgnoresAnEventDeletedMeanwhile(t *testing.T) {
	// Arrange: fan-out resolves recipients (slow: IAM calls) after the event
	// was stored; the Project deletion cascade removed it in between. Failing
	// here would make the sender retry a batch that can never succeed.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	recipients := notificationrepo.NewRecipientRepository(pool)

	// Act
	err := recipients.AddRecipients(ctx, "e-already-deleted", []string{"user-1"})

	// Assert
	if err != nil {
		t.Fatalf("AddRecipients for a deleted event: %v, want nil", err)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_recipients`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("recipient rows = %d (err %v), want 0", rows, err)
	}
}

func TestEventRepository_DeleteByProjectIDWaitsForAnInFlightRecipientInsert(t *testing.T) {
	// Arrange: a fan-out transaction has inserted a recipient for an event of
	// the doomed project but not yet committed. The delete must neither fail
	// with a foreign-key violation nor leave that recipient behind.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	projectID := "proj-doomed"
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{projectEvent("e-1", &projectID)}); err != nil {
		t.Fatalf("seed event: %v", err)
	}
	fanOut, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin fan-out tx: %v", err)
	}
	defer func() { _ = fanOut.Rollback(ctx) }()
	if _, err := fanOut.Exec(ctx,
		`INSERT INTO notification_recipients (notification_event_id, recipient_id) VALUES ('e-1', 'user-1')`); err != nil {
		t.Fatalf("in-flight recipient insert: %v", err)
	}

	// Act: start the delete while the fan-out is still open, then let the
	// fan-out commit.
	var wg sync.WaitGroup
	var deleteErr error
	wg.Go(func() {
		_, deleteErr = events.DeleteByProjectID(ctx, projectID)
	})
	time.Sleep(500 * time.Millisecond)
	if err := fanOut.Commit(ctx); err != nil {
		t.Fatalf("commit fan-out tx: %v", err)
	}
	wg.Wait()

	// Assert
	if deleteErr != nil {
		t.Fatalf("delete raced an in-flight fan-out and failed: %v", deleteErr)
	}
	var rows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_recipients`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("recipient rows = %d (err %v), want 0", rows, err)
	}
}
