package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func TestEventRepository_DeleteStoredBeforeRemovesOldEventsWithTheirRecipientsAndReads(t *testing.T) {
	// Arrange: two events stored 100 days ago and one stored now, each with a
	// recipient who has read it.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	for _, id := range []string{"e-old-1", "e-old-2", "e-new"} {
		seedProjectEvent(t, ctx, events, id, "proj-1")
		if err := recipients.AddRecipients(ctx, id, []string{"user-1"}); err != nil {
			t.Fatalf("add recipients: %v", err)
		}
		if err := reads.MarkRead(ctx, "user-1", id, time.Now()); err != nil {
			t.Fatalf("mark as read: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE notification_events SET stored_at = now() - interval '100 days' WHERE id LIKE 'e-old-%'`); err != nil {
		t.Fatalf("age events: %v", err)
	}
	cutoff := time.Now().Add(-90 * 24 * time.Hour)

	// Act: one row per call, so the limit is observable.
	first, err := events.DeleteStoredBefore(ctx, cutoff, 1)
	if err != nil {
		t.Fatalf("first delete: %v", err)
	}
	second, err := events.DeleteStoredBefore(ctx, cutoff, 10)
	if err != nil {
		t.Fatalf("second delete: %v", err)
	}

	// Assert
	if first != 1 || second != 1 {
		t.Fatalf("deleted = %d then %d, want 1 then 1", first, second)
	}
	for _, table := range []string{"notification_events", "notification_recipients", "notification_reads"} {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 1 {
			t.Errorf("%s rows = %d, want only the new event's", table, n)
		}
	}
}
