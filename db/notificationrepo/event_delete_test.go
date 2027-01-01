package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func seedProjectEvent(t *testing.T, ctx context.Context, events *notificationrepo.EventRepository, id, projectID string) {
	t.Helper()
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID:            id,
		EventType:     "build.completed",
		SourceService: "build",
		Scope:         "PROJECT",
		ProjectID:     &projectID,
		OccurredAt:    time.Now().UTC(),
		Payload:       `{}`,
	}}); err != nil {
		t.Fatalf("seed project event %s: %v", id, err)
	}
}

func TestEventRepository_DeleteByProjectIDRemovesEventsWithTheirRecipientsAndReads(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	seedProjectEvent(t, ctx, events, "e-doomed-1", "proj-doomed")
	seedProjectEvent(t, ctx, events, "e-doomed-2", "proj-doomed")
	seedProjectEvent(t, ctx, events, "e-kept", "proj-kept")
	for _, eventID := range []string{"e-doomed-1", "e-doomed-2", "e-kept"} {
		if err := recipients.AddRecipients(ctx, eventID, []string{"user-1"}); err != nil {
			t.Fatalf("add recipients for %s: %v", eventID, err)
		}
	}
	for _, eventID := range []string{"e-doomed-1", "e-kept"} {
		if _, err := pool.Exec(ctx,
			`INSERT INTO notification_reads (recipient_id, notification_event_id, read_at) VALUES ('user-1', $1, now())`, eventID,
		); err != nil {
			t.Fatalf("seed read for %s: %v", eventID, err)
		}
	}

	// Act
	deleted, err := events.DeleteByProjectID(ctx, "proj-doomed")

	// Assert
	if err != nil {
		t.Fatalf("delete by project id: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2", deleted)
	}
	for table, want := range map[string]int{
		"notification_events":     1,
		"notification_recipients": 1,
		"notification_reads":      1,
	} {
		var got int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if got != want {
			t.Errorf("%s rows = %d, want %d (only the other project's rows survive)", table, got, want)
		}
	}
	var keptEventID string
	if err := pool.QueryRow(ctx, "SELECT id FROM notification_events").Scan(&keptEventID); err != nil || keptEventID != "e-kept" {
		t.Fatalf("surviving event = %q (err %v), want e-kept", keptEventID, err)
	}
}

func TestEventRepository_DeleteByProjectIDIsIdempotent(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	seedProjectEvent(t, ctx, events, "e-once", "proj-doomed")
	if _, err := events.DeleteByProjectID(ctx, "proj-doomed"); err != nil {
		t.Fatalf("first delete: %v", err)
	}

	// Act
	deleted, err := events.DeleteByProjectID(ctx, "proj-doomed")

	// Assert
	if err != nil {
		t.Fatalf("second delete: %v, want nil (nothing left to delete is success)", err)
	}
	if deleted != 0 {
		t.Fatalf("second delete removed %d rows, want 0", deleted)
	}
}

func TestEventRepository_DeleteByProjectIDLeavesProjectlessEventsAlone(t *testing.T) {
	// Arrange: GLOBAL/OPERATOR/PRINCIPAL events carry no project_id and must
	// never be swept up by a project deletion.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	seedEvent(t, ctx, events, "e-global", "GLOBAL")

	// Act
	deleted, err := events.DeleteByProjectID(ctx, "proj-doomed")

	// Assert
	if err != nil {
		t.Fatalf("delete by project id: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0", deleted)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM notification_events").Scan(&count); err != nil || count != 1 {
		t.Fatalf("events = %d (err %v), want 1", count, err)
	}
}
