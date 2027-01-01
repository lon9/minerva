package audit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/auditchrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

func newPlatformServerForTest(events *fakeEventReader) *PlatformServer {
	srv, err := NewPlatformServer(PlatformDeps{
		Events:            events,
		InternalProjectID: testInternalProject,
	})
	if err != nil {
		panic(err)
	}
	return srv
}

// withOperator stamps req with the headers ForwardAuth sets for a Platform
// Operator (ADR-0049: is_operator claim).
func withOperator[T any](req *T, id string) *T {
	setPrincipal(connecttest.Header(req), "user", id)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func TestPlatformServerImplementsTheAuditPlatformAdminServiceHandler(t *testing.T) {
	var _ auditv1connect.AuditPlatformAdminServiceHandler = (*PlatformServer)(nil)
}

func TestNewPlatformServerRefusesToStartWithoutTheInternalProjectID(t *testing.T) {
	// Without it the server has no scope to pin queries to.
	_, err := NewPlatformServer(PlatformDeps{Events: &fakeEventReader{}})

	if err == nil {
		t.Fatal("NewPlatformServer accepted an empty InternalProjectID")
	}
}

func TestNewPlatformServerRefusesToStartWithoutAnEventReader(t *testing.T) {
	_, err := NewPlatformServer(PlatformDeps{InternalProjectID: testInternalProject})

	if err == nil {
		t.Fatal("NewPlatformServer accepted a nil event reader")
	}
}

func TestListPlatformAuditEventsReadsOnlyTheInternalProject(t *testing.T) {
	// Arrange
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events)
	req := withOperator(&auditv1.ListPlatformAuditEventsRequest{}, "op-1")

	// Act
	_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListPlatformAuditEvents: %v", err)
	}
	if events.listCalls != 1 {
		t.Fatalf("List calls = %d, want 1", events.listCalls)
	}
	if got := events.gotFilter.ProjectID; got != testInternalProject {
		t.Errorf("filter project = %q, want the internal project %q", got, testInternalProject)
	}
}

func TestListPlatformAuditEventsAdmitsATrustedSystemService(t *testing.T) {
	// Arrange: platform automation drives the SDK as a trusted service account
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events)
	req := &auditv1.ListPlatformAuditEventsRequest{}
	setPrincipal(connecttest.Header(req), "service_account", "sa-automation")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")

	// Act
	_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListPlatformAuditEvents: %v", err)
	}
	if events.listCalls != 1 {
		t.Errorf("List calls = %d, want 1", events.listCalls)
	}
}

func TestListPlatformAuditEventsDeniesCallersWhoAreNotOperators(t *testing.T) {
	tests := []struct {
		name  string
		build func() *auditv1.ListPlatformAuditEventsRequest
	}{
		{"plain user", func() *auditv1.ListPlatformAuditEventsRequest {
			return withUser(&auditv1.ListPlatformAuditEventsRequest{}, "user-1")
		}},
		{"service account claiming operator", func() *auditv1.ListPlatformAuditEventsRequest {
			req := &auditv1.ListPlatformAuditEventsRequest{}
			setPrincipal(connecttest.Header(req), "service_account", "sa-1")
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
			return req
		}},
		{"operator flag with a non-true value", func() *auditv1.ListPlatformAuditEventsRequest {
			req := &auditv1.ListPlatformAuditEventsRequest{}
			setPrincipal(connecttest.Header(req), "user", "user-1")
			connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "1")
			return req
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			events := &fakeEventReader{}
			srv := newPlatformServerForTest(events)

			_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), tc.build()))

			wantCode(t, err, connect.CodePermissionDenied)
			if events.listCalls != 0 {
				t.Errorf("store read %d times for a denied caller", events.listCalls)
			}
		})
	}
}

func TestListPlatformAuditEventsRejectsARequestWithoutACaller(t *testing.T) {
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events)

	_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), &auditv1.ListPlatformAuditEventsRequest{}))

	wantCode(t, err, connect.CodeUnauthenticated)
	if events.listCalls != 0 {
		t.Errorf("store read %d times without a caller", events.listCalls)
	}
}

func TestListPlatformAuditEventsValidatesOnlyAfterTheOperatorCheck(t *testing.T) {
	// A caller without access must learn nothing about the input rules.
	srv := newPlatformServerForTest(&fakeEventReader{})
	req := withUser(&auditv1.ListPlatformAuditEventsRequest{PageToken: "!!not-a-token!!"}, "user-1")

	_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
}

func TestListPlatformAuditEventsPassesEveryFilterToTheRepository(t *testing.T) {
	// Arrange
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events)
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	req := withOperator(&auditv1.ListPlatformAuditEventsRequest{
		StartTime:    timestamppb.New(from),
		EndTime:      timestamppb.New(to),
		ActorId:      "user-7",
		ActorType:    auditv1.ActorType_ACTOR_TYPE_OPERATOR,
		Action:       "iam.operators.grant",
		ResourceType: "operator",
		ResourceId:   "user-8",
		Outcome:      auditv1.Outcome_OUTCOME_DENIED,
		PageSize:     25,
	}, "op-1")

	// Act
	if _, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("ListPlatformAuditEvents: %v", err)
	}

	// Assert
	got := events.gotFilter
	want := auditchrepo.ListFilter{
		ProjectID:    testInternalProject,
		From:         from,
		To:           to,
		ActorID:      "user-7",
		ActorType:    "operator",
		Action:       "iam.operators.grant",
		ResourceType: "operator",
		ResourceID:   "user-8",
		Outcome:      "denied",
		PageSize:     25,
	}
	if got != want {
		t.Errorf("filter = %+v, want %+v", got, want)
	}
}

func TestListPlatformAuditEventsRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		msg  *auditv1.ListPlatformAuditEventsRequest
	}{
		{"unknown actor_type", &auditv1.ListPlatformAuditEventsRequest{ActorType: auditv1.ActorType(99)}},
		{"unknown outcome", &auditv1.ListPlatformAuditEventsRequest{Outcome: auditv1.Outcome(99)}},
		{"negative page_size", &auditv1.ListPlatformAuditEventsRequest{PageSize: -1}},
		{"malformed page_token", &auditv1.ListPlatformAuditEventsRequest{PageToken: "!!not-a-token!!"}},
		{"from after to", &auditv1.ListPlatformAuditEventsRequest{
			StartTime: timestamppb.New(time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)),
			EndTime:   timestamppb.New(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)),
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			events := &fakeEventReader{}
			srv := newPlatformServerForTest(events)

			_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(tc.msg, "op-1")))

			wantCode(t, err, connect.CodeInvalidArgument)
			if events.listCalls != 0 {
				t.Errorf("store read %d times for an invalid request", events.listCalls)
			}
		})
	}
}

func TestListPlatformAuditEventsConvertsStoredEventsAndIssuesTheNextToken(t *testing.T) {
	// Arrange
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	stored := storedEvent(testEventID, testInternalProject, at)
	events := &fakeEventReader{page: auditchrepo.Page{
		Events: []auditchrepo.Event{stored},
		Next:   &auditchrepo.Cursor{OccurredAt: at, ID: testEventID},
	}}
	srv := newPlatformServerForTest(events)

	// Act
	resp, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{}, "op-1")))

	// Assert
	if err != nil {
		t.Fatalf("ListPlatformAuditEvents: %v", err)
	}
	if len(resp.GetEvents()) != 1 || resp.GetEvents()[0].GetAuditEventId() != testEventID {
		t.Fatalf("events = %v, want the one stored event", resp.GetEvents())
	}
	if resp.GetEvents()[0].GetProjectId() != testInternalProject {
		t.Errorf("project_id = %q, want the internal project", resp.GetEvents()[0].GetProjectId())
	}
	if resp.GetNextPageToken() == "" {
		t.Error("next_page_token is empty though the store reported a next page")
	}
}

func TestListPlatformAuditEventsPageTokenRoundTripsThroughTheRepositoryCursor(t *testing.T) {
	// Arrange: first page yields a token, second request presents it.
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	events := &fakeEventReader{page: auditchrepo.Page{Next: &auditchrepo.Cursor{OccurredAt: at, ID: testEventID}}}
	srv := newPlatformServerForTest(events)
	first, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{}, "op-1")))
	if err != nil {
		t.Fatalf("first page: %v", err)
	}

	// Act
	_, err = srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{PageToken: first.GetNextPageToken()}, "op-1")))

	// Assert
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if c := events.gotFilter.Cursor; c == nil || !c.OccurredAt.Equal(at) || c.ID != testEventID {
		t.Errorf("cursor = %+v, want (%v, %s)", c, at, testEventID)
	}
}

func TestListPlatformAuditEventsNeverReturnsATenantsEvent(t *testing.T) {
	// A store that ignored the project scope must still not leak a tenant's
	// event through the platform API (the same guarantee Get gives): fail closed
	// rather than serve a page that mixes the tenant's event in.
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	events := &fakeEventReader{page: auditchrepo.Page{Events: []auditchrepo.Event{
		storedEvent(testEventID, testInternalProject, at),
		storedEvent("01J00000000000000000000002", testProject, at),
	}}}
	srv := newPlatformServerForTest(events)

	resp, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{}, "op-1")))

	wantCode(t, err, connect.CodeInternal)
	if resp != nil {
		t.Errorf("response = %v, want none when a tenant's event was in the page", resp)
	}
	if strings.Contains(err.Error(), testProject) {
		t.Errorf("error names the tenant project: %v", err)
	}
}

func TestListPlatformAuditEventsHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{listErr: errors.New("dial tcp 10.0.0.5:9000: connection refused")}
	srv := newPlatformServerForTest(events)

	_, err := srv.ListPlatformAuditEvents(connecttest.WithRequest(t, context.Background(), withOperator(&auditv1.ListPlatformAuditEventsRequest{}, "op-1")))

	wantCode(t, err, connect.CodeInternal)
	if strings.Contains(err.Error(), "10.0.0.5") {
		t.Errorf("error leaks store detail: %v", err)
	}
}

func TestGetPlatformAuditEventReturnsTheInternalProjectsEvent(t *testing.T) {
	// Arrange
	at := time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
	events := &fakeEventReader{event: storedEvent(testEventID, testInternalProject, at)}
	srv := newPlatformServerForTest(events)
	req := withOperator(&auditv1.GetPlatformAuditEventRequest{AuditEventId: testEventID}, "op-1")

	// Act
	resp, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetPlatformAuditEvent: %v", err)
	}
	if resp.GetAuditEventId() != testEventID {
		t.Errorf("id = %q, want %q", resp.GetAuditEventId(), testEventID)
	}
	if events.gotGetPID != testInternalProject || events.gotGetID != testEventID {
		t.Errorf("Get(%q, %q), want the internal project and %q", events.gotGetPID, events.gotGetID, testEventID)
	}
}

func TestGetPlatformAuditEventNeverReturnsATenantsEvent(t *testing.T) {
	// A store that ignored the project scope must still not leak the tenant's
	// event through the platform API.
	events := &fakeEventReader{event: storedEvent(testEventID, testProject, time.Now())}
	srv := newPlatformServerForTest(events)
	req := withOperator(&auditv1.GetPlatformAuditEventRequest{AuditEventId: testEventID}, "op-1")

	_, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeNotFound)
}

func TestGetPlatformAuditEventReportsAnUnknownEventAsNotFound(t *testing.T) {
	events := &fakeEventReader{getErr: auditchrepo.ErrNotFound}
	srv := newPlatformServerForTest(events)
	req := withOperator(&auditv1.GetPlatformAuditEventRequest{AuditEventId: testEventID}, "op-1")

	_, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeNotFound)
}

func TestGetPlatformAuditEventDeniesCallersWhoAreNotOperators(t *testing.T) {
	events := &fakeEventReader{event: storedEvent(testEventID, testInternalProject, time.Now())}
	srv := newPlatformServerForTest(events)
	req := withUser(&auditv1.GetPlatformAuditEventRequest{AuditEventId: testEventID}, "user-1")

	_, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if events.getCalls != 0 {
		t.Errorf("store read %d times for a denied caller", events.getCalls)
	}
}

func TestGetPlatformAuditEventRejectsARequestWithoutACaller(t *testing.T) {
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events)

	_, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), &auditv1.GetPlatformAuditEventRequest{AuditEventId: testEventID}))

	wantCode(t, err, connect.CodeUnauthenticated)
	if events.getCalls != 0 {
		t.Errorf("store read %d times without a caller", events.getCalls)
	}
}

func TestGetPlatformAuditEventRejectsAMalformedEventID(t *testing.T) {
	events := &fakeEventReader{}
	srv := newPlatformServerForTest(events)
	req := withOperator(&auditv1.GetPlatformAuditEventRequest{AuditEventId: "not-a-ulid"}, "op-1")

	_, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
	if events.getCalls != 0 {
		t.Errorf("store read %d times for a malformed id", events.getCalls)
	}
}

func TestGetPlatformAuditEventHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{getErr: errors.New("dial tcp 10.0.0.5:9000: connection refused")}
	srv := newPlatformServerForTest(events)
	req := withOperator(&auditv1.GetPlatformAuditEventRequest{AuditEventId: testEventID}, "op-1")

	_, err := srv.GetPlatformAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
	if strings.Contains(err.Error(), "10.0.0.5") {
		t.Errorf("error leaks store detail: %v", err)
	}
}
