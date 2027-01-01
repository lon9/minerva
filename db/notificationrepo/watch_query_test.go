package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func TestEventRepository_WatermarkReturnsTheZeroCursorWhenNoEventsAreVisible(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)

	// Act
	got, err := events.Watermark(ctx, "user-1")

	// Assert
	if err != nil {
		t.Fatalf("watermark: %v", err)
	}
	if got != (notificationrepo.Cursor{}) {
		t.Fatalf("watermark = %+v, want the zero Cursor", got)
	}
}

func TestEventRepository_WatermarkReturnsTheNewestVisibleEventsCursor(t *testing.T) {
	// Arrange: two GLOBAL events visible to every recipient, newest is e2.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	seedEventAt(t, ctx, events, "e1", "GLOBAL", base)
	seedEventAt(t, ctx, events, "e2", "GLOBAL", base.Add(time.Second))

	// Act
	got, err := events.Watermark(ctx, "user-1")

	// Assert
	if err != nil {
		t.Fatalf("watermark: %v", err)
	}
	if got.ID != "e2" || !got.OccurredAt.Equal(base.Add(time.Second)) {
		t.Fatalf("watermark = %+v, want e2 at %v", got, base.Add(time.Second))
	}
}

func TestEventRepository_ListSinceReturnsOnlyEventsAfterTheCursorOldestFirst(t *testing.T) {
	// Arrange: 3 GLOBAL events; the cursor sits right after e1.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	seedEventAt(t, ctx, events, "e1", "GLOBAL", base)
	seedEventAt(t, ctx, events, "e2", "GLOBAL", base.Add(time.Second))
	seedEventAt(t, ctx, events, "e3", "GLOBAL", base.Add(2*time.Second))

	// Act
	got, err := events.ListSince(ctx, "user-1", notificationrepo.Cursor{OccurredAt: base, ID: "e1"}, 50)

	// Assert
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(got) != 2 || got[0].ID != "e2" || got[1].ID != "e3" {
		t.Fatalf("ids = %v, want [e2 e3] oldest first", ids(got))
	}
}

func TestEventRepository_ListSinceOnlyReturnsEventsVisibleToTheRecipient(t *testing.T) {
	// Arrange: a PRINCIPAL event addressed to someone else must not leak.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	other := "user-2"
	base := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID: "e-other", EventType: "x", SourceService: "svc", Scope: "PRINCIPAL",
		PrincipalID: &other, OccurredAt: base, Payload: `{}`,
	}}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Act
	got, err := events.ListSince(ctx, "user-1", notificationrepo.Cursor{}, 50)

	// Assert
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ids = %v, want none", ids(got))
	}
}

func TestEventRepository_ListSinceCapsAtTheGivenLimit(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	for i := range 3 {
		seedEventAt(t, ctx, events, "e"+string(rune('0'+i)), "GLOBAL", base.Add(time.Duration(i)*time.Second))
	}

	// Act
	got, err := events.ListSince(ctx, "user-1", notificationrepo.Cursor{}, 2)

	// Assert
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2 (capped)", len(got))
	}
}

func TestEventRepository_NotifyDeliversThePayloadToAListeningSession(t *testing.T) {
	// Arrange: a dedicated LISTEN session, mirroring what
	// services/notification.Listener holds in production (design doc 6章).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)

	listenConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire listen conn: %v", err)
	}
	defer listenConn.Release()
	if _, err := listenConn.Exec(ctx, "LISTEN "+notificationrepo.ListenChannel); err != nil {
		t.Fatalf("listen: %v", err)
	}

	// Act
	if err := events.Notify(ctx, "user-1"); err != nil {
		t.Fatalf("notify: %v", err)
	}

	// Assert
	n, err := listenConn.Conn().WaitForNotification(ctx)
	if err != nil {
		t.Fatalf("wait for notification: %v", err)
	}
	if n.Channel != notificationrepo.ListenChannel || n.Payload != "user-1" {
		t.Fatalf("notification = %+v, want channel=%s payload=user-1", n, notificationrepo.ListenChannel)
	}
}

func TestEventRepository_NotifyBatchDeliversOnePayloadPerRecipientInOneRoundTrip(t *testing.T) {
	// Arrange: a dedicated LISTEN session, mirroring what
	// services/notification.Listener holds in production (design doc 6章).
	// FanOutService.FanOut resolves a PROJECT/OPERATOR event's recipients
	// all at once, so NotifyBatch must issue one NOTIFY per recipientID
	// without looping a per-recipient Notify call
	// (the loadtest-notification-worker-publishevents record (git history)'s
	// Resolution "Follow-up" note on the remaining per-recipient pg_notify
	// cost).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)

	listenConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire listen conn: %v", err)
	}
	defer listenConn.Release()
	if _, err := listenConn.Exec(ctx, "LISTEN "+notificationrepo.ListenChannel); err != nil {
		t.Fatalf("listen: %v", err)
	}

	// Act
	want := []string{"user-1", "user-2", "user-3"}
	if err := events.NotifyBatch(ctx, want); err != nil {
		t.Fatalf("notify batch: %v", err)
	}

	// Assert
	got := make([]string, 0, len(want))
	for range want {
		n, err := listenConn.Conn().WaitForNotification(ctx)
		if err != nil {
			t.Fatalf("wait for notification: %v", err)
		}
		if n.Channel != notificationrepo.ListenChannel {
			t.Fatalf("notification channel = %q, want %q", n.Channel, notificationrepo.ListenChannel)
		}
		got = append(got, n.Payload)
	}
	if !equalStringSets(got, want) {
		t.Fatalf("notified payloads = %v, want %v", got, want)
	}
}

func TestEventRepository_NotifyBatchIsANoOpForNoRecipients(t *testing.T) {
	// Arrange: FanOutService.FanOut calls NotifyBatch even when a PROJECT
	// event resolved zero recipients - an empty batch must not error or
	// issue a NOTIFY with an empty payload.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)

	// Act & Assert
	if err := events.NotifyBatch(ctx, nil); err != nil {
		t.Fatalf("notify batch with no recipients: %v", err)
	}
}

func equalStringSets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, s := range a {
		seen[s]++
	}
	for _, s := range b {
		seen[s]--
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

func seedEventAt(t *testing.T, ctx context.Context, events *notificationrepo.EventRepository, id, scope string, at time.Time) {
	t.Helper()
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID: id, EventType: "x", SourceService: "svc", Scope: scope,
		OccurredAt: at, Payload: `{}`,
	}}); err != nil {
		t.Fatalf("seed event %s: %v", id, err)
	}
}

func ids(events []notificationrepo.EventWithRead) []string {
	out := make([]string, len(events))
	for i, e := range events {
		out[i] = e.ID
	}
	return out
}
