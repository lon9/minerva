package audit

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/auditchrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// These tests run QueryServer over the real EventRepository and a migrated
// ClickHouse (testcontainers, like integration_test.go), so the keyset cursor,
// the millisecond precision of page tokens and the project scoping are checked
// against the actual store rather than a fake.

// TestQueryAgainstRealStores runs every scenario against one ClickHouse.
func TestQueryAgainstRealStores(t *testing.T) {
	s := newStack(t)
	scenarios := map[string]func(*testing.T, *stack){
		"pages through every event once, newest first":           testQueryPagesThroughEveryEventOnce,
		"pages events that share a millisecond":                  testQueryPagesEventsSharingAMillisecond,
		"never returns another project's event":                  testQueryNeverReturnsAnotherProjectsEvent,
		"filters by operator actor type":                         testQueryFiltersByOperatorActorType,
		"a denied caller sees nothing of a real event":           testQueryDeniedCallerSeesNothing,
		"a policy change only affects events written afterwards": testRetentionChangeAppliesOnlyToNewEvents,
		"disabling archive needs confirmation":                   testRetentionArchiveDisableNeedsConfirmation,
		"archive bucket is locked while enabled":                 testRetentionArchiveBucketLockedWhileEnabled,
	}
	for name, run := range scenarios {
		t.Run(name, func(t *testing.T) { run(t, s) })
	}
}

// eventID returns the n-th test ULID; ids sort in n order.
func eventID(n int) string { return fmt.Sprintf("01J%023d", n) }

func seed(t *testing.T, s *stack, token string, events ...auditchrepo.Event) {
	t.Helper()
	for i := range events {
		if events[i].ActorType == "" {
			events[i].ActorType = "user"
		}
		events[i].ActorID = "user-1"
		events[i].Action = "iam.rolebindings.create"
		events[i].ResourceType = "role_binding"
		events[i].ResourceID = "rb-1"
		events[i].Outcome = "success"
		events[i].RetentionClass = "90d"
		events[i].SourceService = "iam-admin"
		events[i].Metadata = "{}"
	}
	if err := s.repo.BatchInsert(context.Background(), events, token); err != nil {
		t.Fatalf("seed %s: %v", token, err)
	}
}

func newRealQueryServer(s *stack, allowed bool) *QueryServer {
	srv, err := NewQueryServer(QueryDeps{
		Events:   s.repo,
		Policies: s.policies,
		Authz:    &fakeChecker{allowed: allowed},
		Buckets:  &fakeBucketVerifier{},
	})
	if err != nil {
		panic(err)
	}
	return srv
}

func pageThrough(t *testing.T, srv *QueryServer, msg *auditv1.ListAuditEventsRequest) (ids []string, pages int) {
	t.Helper()
	for {
		resp, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(msg, "user-1")))
		if err != nil {
			t.Fatalf("ListAuditEvents page %d: %v", pages+1, err)
		}
		pages++
		for _, e := range resp.GetEvents() {
			ids = append(ids, e.GetAuditEventId())
		}
		if resp.GetNextPageToken() == "" {
			return ids, pages
		}
		msg.PageToken = resp.GetNextPageToken()
		if pages > 20 {
			t.Fatal("paging did not terminate")
		}
	}
}

func testQueryPagesThroughEveryEventOnce(t *testing.T, s *stack) {
	// Arrange: five events of proj-page, one second apart, plus noise in another project.
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	var events []auditchrepo.Event
	for i := 1; i <= 5; i++ {
		events = append(events, auditchrepo.Event{ID: eventID(i), ProjectID: "proj-page", OccurredAt: base.Add(time.Duration(i) * time.Second)})
	}
	seed(t, s, "page-1", events...)
	seed(t, s, "page-noise", auditchrepo.Event{ID: eventID(90), ProjectID: "proj-noise", OccurredAt: base})
	srv := newRealQueryServer(s, true)

	// Act
	ids, pages := pageThrough(t, srv, &auditv1.ListAuditEventsRequest{ProjectId: "proj-page", PageSize: 2})

	// Assert
	want := []string{eventID(5), eventID(4), eventID(3), eventID(2), eventID(1)}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if pages != 3 {
		t.Errorf("pages = %d, want 3 (2+2+1)", pages)
	}
}

func testQueryPagesEventsSharingAMillisecond(t *testing.T, s *stack) {
	// Arrange: four events at the same occurred_at. The cursor must break the tie
	// on id and survive the round trip through the page_token.
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Millisecond)
	var events []auditchrepo.Event
	for i := 1; i <= 4; i++ {
		events = append(events, auditchrepo.Event{ID: eventID(100 + i), ProjectID: "proj-tie", OccurredAt: at})
	}
	seed(t, s, "tie-1", events...)
	srv := newRealQueryServer(s, true)

	// Act
	ids, _ := pageThrough(t, srv, &auditv1.ListAuditEventsRequest{ProjectId: "proj-tie", PageSize: 1})

	// Assert
	want := []string{eventID(104), eventID(103), eventID(102), eventID(101)}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("ids = %v, want %v (no event skipped or repeated across pages)", ids, want)
	}
}

func testQueryNeverReturnsAnotherProjectsEvent(t *testing.T, s *stack) {
	// Arrange
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	seed(t, s, "iso-a", auditchrepo.Event{ID: eventID(201), ProjectID: "proj-a", OccurredAt: at})
	seed(t, s, "iso-b", auditchrepo.Event{ID: eventID(202), ProjectID: "proj-b", OccurredAt: at})
	srv := newRealQueryServer(s, true)

	// Act: proj-a's reader asks for proj-b's event id.
	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetAuditEventRequest{ProjectId: "proj-a", AuditEventId: eventID(202)}, "user-1")))
	own, ownErr := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetAuditEventRequest{ProjectId: "proj-a", AuditEventId: eventID(201)}, "user-1")))
	ids, _ := pageThrough(t, srv, &auditv1.ListAuditEventsRequest{ProjectId: "proj-a"})

	// Assert
	wantCode(t, err, connect.CodeNotFound)
	if ownErr != nil || own.GetProjectId() != "proj-a" {
		t.Errorf("own event: %v, %v", own, ownErr)
	}
	for _, id := range ids {
		if id == eventID(202) {
			t.Errorf("list of proj-a contains proj-b's event %s", id)
		}
	}
}

func testQueryFiltersByOperatorActorType(t *testing.T, s *stack) {
	// Arrange
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	seed(t, s, "op-1",
		auditchrepo.Event{ID: eventID(301), ProjectID: "proj-op", OccurredAt: at, ActorType: "user"},
		auditchrepo.Event{ID: eventID(302), ProjectID: "proj-op", OccurredAt: at.Add(time.Second), ActorType: "operator"},
		auditchrepo.Event{ID: eventID(303), ProjectID: "proj-op", OccurredAt: at.Add(2 * time.Second), ActorType: "service_account"},
	)
	srv := newRealQueryServer(s, true)

	// Act
	ids, _ := pageThrough(t, srv, &auditv1.ListAuditEventsRequest{ProjectId: "proj-op", ActorType: auditv1.ActorType_ACTOR_TYPE_OPERATOR})

	// Assert
	if fmt.Sprint(ids) != fmt.Sprint([]string{eventID(302)}) {
		t.Errorf("ids = %v, want only the operator event %s", ids, eventID(302))
	}
}

func testQueryDeniedCallerSeesNothing(t *testing.T, s *stack) {
	// Arrange
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	seed(t, s, "deny-1", auditchrepo.Event{ID: eventID(401), ProjectID: "proj-deny", OccurredAt: at})
	srv := newRealQueryServer(s, false)

	// Act
	_, listErr := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.ListAuditEventsRequest{ProjectId: "proj-deny"}, "user-1")))
	_, getErr := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetAuditEventRequest{ProjectId: "proj-deny", AuditEventId: eventID(401)}, "user-1")))

	// Assert
	wantCode(t, listErr, connect.CodePermissionDenied)
	wantCode(t, getErr, connect.CodePermissionDenied)
}
