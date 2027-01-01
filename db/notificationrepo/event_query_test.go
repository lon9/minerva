package notificationrepo_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
)

func TestEventRepository_ListReturnsSeverityAndDefaultsEmptyToInfo(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)

	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID: "e-warn", EventType: "x", SourceService: "svc", Scope: "GLOBAL",
		Severity: "WARNING", OccurredAt: base, Payload: `{}`,
	}}); err != nil {
		t.Fatalf("create warning event: %v", err)
	}
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID: "e-unset", EventType: "x", SourceService: "svc", Scope: "GLOBAL",
		OccurredAt: base.Add(time.Second), Payload: `{}`,
	}}); err != nil {
		t.Fatalf("create severity-unset event: %v", err)
	}

	// Act
	page, err := events.List(ctx, "user-1", notificationrepo.ListOptions{})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	got := map[string]string{}
	for _, e := range page.Events {
		got[e.ID] = e.Severity
	}
	if got["e-warn"] != "WARNING" {
		t.Errorf("e-warn severity = %q, want WARNING", got["e-warn"])
	}
	if got["e-unset"] != "INFO" {
		t.Errorf("e-unset severity = %q, want INFO (default)", got["e-unset"])
	}
}

func TestEventRepository_ListMinSeverityExcludesLowerSeverities(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)

	mustCreate := func(id, severity string, occurredAt time.Time) {
		t.Helper()
		if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
			ID: id, EventType: "x", SourceService: "svc", Scope: "GLOBAL",
			Severity: severity, OccurredAt: occurredAt, Payload: `{}`,
		}}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	mustCreate("e-info", "INFO", base)
	mustCreate("e-warning", "WARNING", base.Add(time.Second))
	mustCreate("e-error", "ERROR", base.Add(2*time.Second))

	// Act
	page, err := events.List(ctx, "user-1", notificationrepo.ListOptions{MinSeverity: "WARNING"})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var gotIDs []string
	for _, e := range page.Events {
		gotIDs = append(gotIDs, e.ID)
	}
	want := []string{"e-error", "e-warning"} // newest first, INFO excluded
	if len(gotIDs) != len(want) {
		t.Fatalf("ids = %v, want %v", gotIDs, want)
	}
	for i := range want {
		if gotIDs[i] != want[i] {
			t.Fatalf("ids = %v, want %v", gotIDs, want)
		}
	}
}

func TestEventRepository_ListReturnsEveryScopeAddressedToTheRecipient(t *testing.T) {
	// Arrange: design doc 5章's four scopes, all addressed (directly or via
	// fan-out) to "user-1", plus one PROJECT event fanned out to someone else
	// that must not appear.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)

	principalID := "user-1"
	otherPrincipalID := "user-2"
	base := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)

	mustCreate := func(id, scope string, principalID *string, occurredAt time.Time) {
		t.Helper()
		if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
			ID: id, EventType: "x", SourceService: "svc", Scope: scope,
			PrincipalID: principalID, OccurredAt: occurredAt, Payload: `{}`,
		}}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}

	mustCreate("e-principal-mine", "PRINCIPAL", &principalID, base)
	mustCreate("e-principal-other", "PRINCIPAL", &otherPrincipalID, base.Add(time.Second))
	mustCreate("e-global", "GLOBAL", nil, base.Add(2*time.Second))
	mustCreate("e-project-mine", "PROJECT", nil, base.Add(3*time.Second))
	mustCreate("e-project-other", "PROJECT", nil, base.Add(4*time.Second))

	if err := recipients.AddRecipients(ctx, "e-project-mine", []string{principalID}); err != nil {
		t.Fatalf("fan out mine: %v", err)
	}
	if err := recipients.AddRecipients(ctx, "e-project-other", []string{otherPrincipalID}); err != nil {
		t.Fatalf("fan out other: %v", err)
	}

	// Act
	page, err := events.List(ctx, principalID, notificationrepo.ListOptions{UnreadOnly: true})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var gotIDs []string
	for _, e := range page.Events {
		gotIDs = append(gotIDs, e.ID)
		if e.ReadAt != nil {
			t.Fatalf("event %s read_at = %v, want nil (unread)", e.ID, *e.ReadAt)
		}
	}
	want := []string{"e-project-mine", "e-global", "e-principal-mine"} // newest first (occurred_at DESC)
	if len(gotIDs) != len(want) {
		t.Fatalf("ids = %v, want %v", gotIDs, want)
	}
	for i := range want {
		if gotIDs[i] != want[i] {
			t.Fatalf("ids = %v, want %v", gotIDs, want)
		}
	}
	if page.Next != nil {
		t.Fatalf("next cursor = %v, want nil (single page)", page.Next)
	}
}

func TestEventRepository_ListUnreadOnlyExcludesAlreadyReadEvents(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e1", "GLOBAL")
	if err := reads.MarkRead(ctx, "user-1", "e1", time.Now().UTC()); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	// Act
	page, err := events.List(ctx, "user-1", notificationrepo.ListOptions{UnreadOnly: true})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Events) != 0 {
		t.Fatalf("got %d unread events, want 0", len(page.Events))
	}
}

func TestEventRepository_ListWithoutUnreadOnlyIncludesReadEventsWithTheirReadAt(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e1", "GLOBAL")
	readAt := time.Date(2026, 9, 23, 13, 0, 0, 0, time.UTC)
	if err := reads.MarkRead(ctx, "user-1", "e1", readAt); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	// Act
	page, err := events.List(ctx, "user-1", notificationrepo.ListOptions{UnreadOnly: false})

	// Assert
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Events) != 1 {
		t.Fatalf("got %d events, want 1", len(page.Events))
	}
	got := page.Events[0]
	if got.ReadAt == nil || !got.ReadAt.Equal(readAt) {
		t.Fatalf("read_at = %v, want %v", got.ReadAt, readAt)
	}
}

func TestEventRepository_ListDoesNotDuplicateGlobalEventsAcrossRecipients(t *testing.T) {
	// Arrange: design doc 5章 - GLOBAL rows are never fanned out into
	// notification_recipients, so two different recipients must both see the
	// same single GLOBAL row as unread.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	seedEvent(t, ctx, events, "e1", "GLOBAL")

	// Act
	pageA, errA := events.List(ctx, "user-a", notificationrepo.ListOptions{UnreadOnly: true})
	pageB, errB := events.List(ctx, "user-b", notificationrepo.ListOptions{UnreadOnly: true})

	// Assert
	if errA != nil || errB != nil {
		t.Fatalf("list errs = %v, %v", errA, errB)
	}
	if len(pageA.Events) != 1 || len(pageB.Events) != 1 {
		t.Fatalf("gotA=%d gotB=%d, want 1 and 1", len(pageA.Events), len(pageB.Events))
	}
}

func TestEventRepository_ListPaginatesByOccurredAtAndID(t *testing.T) {
	// Arrange: 5 GLOBAL events, paged 2 at a time. Newest first, no overlap or
	// gap across pages, and the final page reports no next cursor.
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	base := time.Date(2026, 9, 23, 12, 0, 0, 0, time.UTC)
	var wantIDs []string
	for i := range 5 {
		id := "e" + string(rune('0'+i))
		if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
			ID: id, EventType: "x", SourceService: "svc", Scope: "GLOBAL",
			OccurredAt: base.Add(time.Duration(i) * time.Second), Payload: `{}`,
		}}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
		wantIDs = append([]string{id}, wantIDs...) // newest first
	}

	// Act
	var gotIDs []string
	var cursor *notificationrepo.Cursor
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatalf("too many pages, possible infinite loop")
		}
		page, err := events.List(ctx, "user-1", notificationrepo.ListOptions{PageSize: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("list page %d: %v", pages, err)
		}
		for _, e := range page.Events {
			gotIDs = append(gotIDs, e.ID)
		}
		if page.Next == nil {
			break
		}
		cursor = page.Next
	}

	// Assert
	if len(gotIDs) != len(wantIDs) {
		t.Fatalf("ids = %v, want %v", gotIDs, wantIDs)
	}
	for i := range wantIDs {
		if gotIDs[i] != wantIDs[i] {
			t.Fatalf("ids = %v, want %v", gotIDs, wantIDs)
		}
	}
}

func TestEventRepository_VisibleReportsWhetherTheEventIsAddressedToTheRecipient(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	recipients := notificationrepo.NewRecipientRepository(pool)
	principalID := "user-1"
	if _, err := events.CreateBatch(ctx, []notificationrepo.Event{{
		ID: "e-mine", EventType: "x", SourceService: "svc", Scope: "PRINCIPAL",
		PrincipalID: &principalID, OccurredAt: time.Now().UTC(), Payload: `{}`,
	}}); err != nil {
		t.Fatalf("create mine: %v", err)
	}
	seedEvent(t, ctx, events, "e-project-not-fanned-out", "PROJECT")
	seedEvent(t, ctx, events, "e-project-fanned-out", "PROJECT")
	if err := recipients.AddRecipients(ctx, "e-project-fanned-out", []string{principalID}); err != nil {
		t.Fatalf("fan out: %v", err)
	}

	tests := []struct {
		name    string
		eventID string
		want    bool
	}{
		{"addressed to the recipient", "e-mine", true},
		{"fanned out to the recipient", "e-project-fanned-out", true},
		{"not fanned out to the recipient", "e-project-not-fanned-out", false},
		{"does not exist", "e-missing", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got, err := events.Visible(ctx, principalID, tt.eventID)

			// Assert
			if err != nil {
				t.Fatalf("visible: %v", err)
			}
			if got != tt.want {
				t.Fatalf("visible = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestEventRepository_CountUnreadCountsOnlyEventsVisibleAndUnreadByTheRecipient(t *testing.T) {
	// Arrange
	ctx := context.Background()
	pool := dbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)
	seedEvent(t, ctx, events, "e-unread", "GLOBAL")
	seedEvent(t, ctx, events, "e-read", "GLOBAL")
	if err := reads.MarkRead(ctx, "user-1", "e-read", time.Now().UTC()); err != nil {
		t.Fatalf("mark read: %v", err)
	}

	// Act
	got, err := events.CountUnread(ctx, "user-1")

	// Assert
	if err != nil {
		t.Fatalf("count unread: %v", err)
	}
	if got != 1 {
		t.Fatalf("count = %d, want 1", got)
	}
}
