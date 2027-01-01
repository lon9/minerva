package audit

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/auditchrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// These tests run PlatformServer over the real EventRepository and a migrated
// ClickHouse (testcontainers, like query_integration_test.go), so the project
// pinning that keeps tenant events off the Operator API is checked against the
// actual store rather than a fake.

// TestPlatformAgainstRealStores runs every scenario against one ClickHouse.
func TestPlatformAgainstRealStores(t *testing.T) {
	s := newStack(t)
	scenarios := map[string]func(*testing.T, *stack){
		"lists only the internal project's events, newest first": testPlatformListsOnlyInternalEvents,
		"filters the platform events by operator actor type":     testPlatformFiltersByOperatorActorType,
		"never returns a tenant's event by id":                   testPlatformNeverReturnsATenantsEventByID,
		"pages through the platform events once":                 testPlatformPagesThroughEveryEventOnce,
		"a non-operator sees nothing of a real platform event":   testPlatformNonOperatorSeesNothing,
	}
	for name, run := range scenarios {
		t.Run(name, func(t *testing.T) { run(t, s) })
	}
}

func newRealPlatformServer(s *stack) *PlatformServer {
	srv, err := NewPlatformServer(PlatformDeps{Events: s.repo, InternalProjectID: testInternalProject})
	if err != nil {
		panic(err)
	}
	return srv
}

func platformIDs(events []*auditv1.AuditEvent) []string {
	ids := make([]string, len(events))
	for i, e := range events {
		ids[i] = e.GetAuditEventId()
	}
	return ids
}

func testPlatformListsOnlyInternalEvents(t *testing.T, s *stack) {
	// Arrange: two platform events and a tenant's event at the same time. The
	// window keeps this scenario clear of the other scenarios' events.
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	seed(t, s, "plat-list-internal",
		auditchrepo.Event{ID: eventID(301), ProjectID: testInternalProject, OccurredAt: base.Add(time.Second)},
		auditchrepo.Event{ID: eventID(302), ProjectID: testInternalProject, OccurredAt: base.Add(2 * time.Second)},
	)
	seed(t, s, "plat-list-tenant", auditchrepo.Event{ID: eventID(303), ProjectID: "proj-tenant", OccurredAt: base.Add(3 * time.Second)})
	srv := newRealPlatformServer(s)

	// Act
	resp, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{
		StartTime: timestamppb.New(base),
		EndTime:   timestamppb.New(base.Add(time.Minute)),
	}, "op-1")))

	// Assert
	if err != nil {
		t.Fatalf("ListPlatformAuditEvents: %v", err)
	}
	want := []string{eventID(302), eventID(301)}
	if got := platformIDs(resp.GetEvents()); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ids = %v, want %v (the tenant's event %s must not appear)", got, want, eventID(303))
	}
}

func testPlatformFiltersByOperatorActorType(t *testing.T, s *stack) {
	// Arrange
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Millisecond)
	seed(t, s, "plat-actor-user", auditchrepo.Event{ID: eventID(311), ProjectID: testInternalProject, OccurredAt: base, ActorType: "user"})
	seed(t, s, "plat-actor-op", auditchrepo.Event{ID: eventID(312), ProjectID: testInternalProject, OccurredAt: base.Add(time.Second), ActorType: "operator"})
	srv := newRealPlatformServer(s)

	// Act
	resp, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{
		ActorType: auditv1.ActorType_ACTOR_TYPE_OPERATOR,
		StartTime: timestamppb.New(base.Add(-time.Minute)),
		EndTime:   timestamppb.New(base.Add(time.Minute)),
	}, "op-1")))

	// Assert
	if err != nil {
		t.Fatalf("ListPlatformAuditEvents: %v", err)
	}
	if got := platformIDs(resp.GetEvents()); fmt.Sprint(got) != fmt.Sprint([]string{eventID(312)}) {
		t.Errorf("ids = %v, want only the operator event %s", got, eventID(312))
	}
}

func testPlatformNeverReturnsATenantsEventByID(t *testing.T, s *stack) {
	// Arrange: a real tenant event and a real platform event.
	at := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Millisecond)
	seed(t, s, "plat-get-tenant", auditchrepo.Event{ID: eventID(321), ProjectID: "proj-tenant", OccurredAt: at})
	seed(t, s, "plat-get-internal", auditchrepo.Event{ID: eventID(322), ProjectID: testInternalProject, OccurredAt: at})
	srv := newRealPlatformServer(s)
	get := func(id string) (*auditv1.AuditEvent, error) {
		return srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.GetPlatformAuditEventRequest{AuditEventId: id}, "op-1")))
	}

	// Act
	_, tenantErr := get(eventID(321))
	_, missingErr := get(eventID(399))
	internal, internalErr := get(eventID(322))

	// Assert: the tenant's event is indistinguishable from a missing one.
	wantCode(t, tenantErr, connect.CodeNotFound)
	wantCode(t, missingErr, connect.CodeNotFound)
	if tenantErr.Error() != missingErr.Error() {
		t.Errorf("tenant event error %q differs from missing event error %q", tenantErr, missingErr)
	}
	if internalErr != nil {
		t.Fatalf("GetPlatformAuditEvent of a platform event: %v", internalErr)
	}
	if internal.GetAuditEventId() != eventID(322) || internal.GetProjectId() != testInternalProject {
		t.Errorf("event = %v, want the platform event %s", internal, eventID(322))
	}
}

func testPlatformPagesThroughEveryEventOnce(t *testing.T, s *stack) {
	// Arrange: five platform events, one second apart, in a window of their own.
	base := time.Now().UTC().Add(-4 * time.Hour).Truncate(time.Millisecond)
	var events []auditchrepo.Event
	for i := 1; i <= 5; i++ {
		events = append(events, auditchrepo.Event{ID: eventID(330 + i), ProjectID: testInternalProject, OccurredAt: base.Add(time.Duration(i) * time.Second)})
	}
	seed(t, s, "plat-page", events...)
	srv := newRealPlatformServer(s)
	msg := &auditv1.ListPlatformAuditEventsRequest{
		StartTime: timestamppb.New(base),
		EndTime:   timestamppb.New(base.Add(time.Minute)),
		PageSize:  2,
	}

	// Act
	var ids []string
	pages := 0
	for {
		resp, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(msg, "op-1")))
		if err != nil {
			t.Fatalf("ListPlatformAuditEvents page %d: %v", pages+1, err)
		}
		pages++
		ids = append(ids, platformIDs(resp.GetEvents())...)
		if resp.GetNextPageToken() == "" {
			break
		}
		msg.PageToken = resp.GetNextPageToken()
		if pages > 20 {
			t.Fatal("paging did not terminate")
		}
	}

	// Assert
	want := []string{eventID(335), eventID(334), eventID(333), eventID(332), eventID(331)}
	if fmt.Sprint(ids) != fmt.Sprint(want) {
		t.Errorf("ids = %v, want %v", ids, want)
	}
	if pages != 3 {
		t.Errorf("pages = %d, want 3 (2+2+1)", pages)
	}
}

func testPlatformNonOperatorSeesNothing(t *testing.T, s *stack) {
	// Arrange: a real platform event that only an Operator may read.
	at := time.Now().UTC().Add(-5 * time.Hour).Truncate(time.Millisecond)
	seed(t, s, "plat-denied", auditchrepo.Event{ID: eventID(341), ProjectID: testInternalProject, OccurredAt: at})
	srv := newRealPlatformServer(s)

	// Act
	_, listErr := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.ListPlatformAuditEventsRequest{}, "user-1")))
	_, getErr := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.GetPlatformAuditEventRequest{AuditEventId: eventID(341)}, "user-1")))

	// Assert
	wantCode(t, listErr, connect.CodePermissionDenied)
	wantCode(t, getErr, connect.CodePermissionDenied)
}
