package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func TestReadRepository_MarkReadRecordsTheReadRow(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e1", "GLOBAL")
	readAt := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)

	// Act
	err := reads.MarkRead(ctx, "user-1", "e1", readAt)

	// Assert
	if err != nil {
		t.Fatalf("mark read: %v", err)
	}
	var gotReadAt time.Time
	if err := pool.QueryRow(ctx,
		`SELECT read_at FROM notification_reads WHERE recipient_id = 'user-1' AND notification_event_id = 'e1'`,
	).Scan(&gotReadAt); err != nil {
		t.Fatalf("select back: %v", err)
	}
	if !gotReadAt.Equal(readAt) {
		t.Fatalf("read_at = %v, want %v", gotReadAt, readAt)
	}
}

func TestReadRepository_MarkReadIsIdempotentAndKeepsTheFirstReadAt(t *testing.T) {
	// Arrange: design doc 5章 - a read row is created only once; marking again
	// must not error or move read_at forward.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e1", "GLOBAL")
	firstReadAt := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	if err := reads.MarkRead(ctx, "user-1", "e1", firstReadAt); err != nil {
		t.Fatalf("first mark: %v", err)
	}

	// Act
	err := reads.MarkRead(ctx, "user-1", "e1", firstReadAt.Add(time.Hour))

	// Assert
	if err != nil {
		t.Fatalf("second mark: %v", err)
	}
	var gotReadAt time.Time
	if err := pool.QueryRow(ctx,
		`SELECT read_at FROM notification_reads WHERE recipient_id = 'user-1' AND notification_event_id = 'e1'`,
	).Scan(&gotReadAt); err != nil {
		t.Fatalf("select back: %v", err)
	}
	if !gotReadAt.Equal(firstReadAt) {
		t.Fatalf("read_at = %v, want unchanged %v", gotReadAt, firstReadAt)
	}
}

func TestReadRepository_MarkAllReadMarksOnlyEventsVisibleToTheRecipient(t *testing.T) {
	// Arrange: a GLOBAL event (visible to everyone) and a PROJECT event fanned
	// out to someone else - MarkAllAsRead (design doc 7章) must not leak a read
	// row for an event the recipient cannot see.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e-global", "GLOBAL")
	seedEvent(t, ctx, events, "e-project-other", "PROJECT")
	if err := recipients.AddRecipients(ctx, "e-project-other", []string{"user-2"}); err != nil {
		t.Fatalf("fan out: %v", err)
	}
	readAt := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)

	// Act
	marked, err := reads.MarkAllRead(ctx, "user-1", readAt)

	// Assert
	if err != nil {
		t.Fatalf("mark all read: %v", err)
	}
	if marked != 1 {
		t.Fatalf("marked = %d, want 1", marked)
	}
	page, err := events.List(ctx, "user-1", notificationrepo.ListOptions{UnreadOnly: true})
	if err != nil {
		t.Fatalf("list unread: %v", err)
	}
	if len(page.Events) != 0 {
		t.Fatalf("still %d unread after MarkAllRead, want 0", len(page.Events))
	}
	var gotCount int
	if err := pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM notification_reads WHERE recipient_id = 'user-1'`,
	).Scan(&gotCount); err != nil {
		t.Fatalf("count reads: %v", err)
	}
	if gotCount != 1 {
		t.Fatalf("notification_reads rows for user-1 = %d, want 1 (not e-project-other)", gotCount)
	}
}

func TestReadRepository_MarkAllReadIsIdempotentAndDoesNotRecountAlreadyReadEvents(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e1", "GLOBAL")
	if _, err := reads.MarkAllRead(ctx, "user-1", time.Now().UTC()); err != nil {
		t.Fatalf("first mark all: %v", err)
	}

	// Act
	marked, err := reads.MarkAllRead(ctx, "user-1", time.Now().UTC())

	// Assert
	if err != nil {
		t.Fatalf("second mark all: %v", err)
	}
	if marked != 0 {
		t.Fatalf("marked = %d, want 0 (already read)", marked)
	}
}
