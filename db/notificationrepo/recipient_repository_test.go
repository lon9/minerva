package notificationrepo_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func TestRecipientRepository_AddRecipientsFansOutToEveryRecipient(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	seedEvent(t, ctx, events, "e1", "PROJECT")

	// Act
	err := recipients.AddRecipients(ctx, "e1", []string{"user-1", "user-2", "user-3"})

	// Assert
	if err != nil {
		t.Fatalf("add recipients: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_recipients WHERE notification_event_id = 'e1'`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 3 {
		t.Fatalf("count = %d, want 3", count)
	}
}

func TestRecipientRepository_AddRecipientsIsIdempotent(t *testing.T) {
	// Arrange: Phase 4's fan-out may retry after a partial failure, so
	// re-adding an already-present (event, recipient) pair must not error.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	seedEvent(t, ctx, events, "e1", "PROJECT")
	if err := recipients.AddRecipients(ctx, "e1", []string{"user-1"}); err != nil {
		t.Fatalf("first add: %v", err)
	}

	// Act
	err := recipients.AddRecipients(ctx, "e1", []string{"user-1", "user-2"})

	// Assert
	if err != nil {
		t.Fatalf("second add: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notification_recipients WHERE notification_event_id = 'e1'`).Scan(&count); err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 2 {
		t.Fatalf("count = %d, want 2", count)
	}
}

func TestRecipientRepository_AddRecipientsWithNoRecipientsIsANoop(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	seedEvent(t, ctx, events, "e1", "PROJECT")

	// Act
	err := recipients.AddRecipients(ctx, "e1", nil)

	// Assert
	if err != nil {
		t.Fatalf("add recipients: %v", err)
	}
}
