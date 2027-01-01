package audit

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/auditchrepo"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const (
	testProject         = "proj-1"
	testInternalProject = "00000000-0000-0000-0000-000000000000"
	testEventID         = "01J00000000000000000000001"
)

// fakeEventReader is an in-memory double for the read side of
// auditchrepo.EventRepository. It records the arguments it was called with so
// tests can assert what the server passed down.
type fakeEventReader struct {
	page    auditchrepo.Page
	listErr error
	event   auditchrepo.Event
	getErr  error

	listCalls int
	gotFilter auditchrepo.ListFilter
	getCalls  int
	gotGetPID string
	gotGetID  string
}

func (f *fakeEventReader) List(_ context.Context, filter auditchrepo.ListFilter) (auditchrepo.Page, error) {
	f.listCalls++
	f.gotFilter = filter
	return f.page, f.listErr
}

func (f *fakeEventReader) Get(_ context.Context, projectID, id string) (auditchrepo.Event, error) {
	f.getCalls++
	f.gotGetPID, f.gotGetID = projectID, id
	return f.event, f.getErr
}

// fakeChecker doubles the CheckPermission call of pkg/authz.Client.
type fakeChecker struct {
	allowed bool
	err     error

	calls   int
	gotReqs []*iamv1.CheckPermissionRequest
}

func (f *fakeChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	f.calls++
	f.gotReqs = append(f.gotReqs, in)
	if f.err != nil {
		return nil, f.err
	}
	return &iamv1.CheckPermissionResponse{Allowed: f.allowed}, nil
}

func newQueryServerForTest(events *fakeEventReader, checker *fakeChecker) *QueryServer {
	return newRetentionServerForTest(events, &fakePolicyStore{}, checker)
}

func newRetentionServerForTest(events *fakeEventReader, policies *fakePolicyStore, checker *fakeChecker) *QueryServer {
	srv, err := NewQueryServer(QueryDeps{
		Events:   events,
		Policies: policies,
		Authz:    checker,
	})
	if err != nil {
		panic(err)
	}
	return srv
}

// rawToken builds a page_token from arbitrary text, for tokens this server
// would never issue.
func rawToken(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func TestNewQueryServerRefusesToStartWithoutAPolicyStore(t *testing.T) {
	// The retention RPCs would dereference nil on the first call.
	_, err := NewQueryServer(QueryDeps{Events: &fakeEventReader{}, Authz: &fakeChecker{}})

	if err == nil {
		t.Fatal("NewQueryServer accepted a nil policy store")
	}
}

// withUser stamps req with the headers Traefik's ForwardAuth would set.
func withUser[T any](req *T, id string) *T {
	setPrincipal(connecttest.Header(req), "user", id)
	return req
}

func setPrincipal(h http.Header, principalType, id string) {
	h.Set(forwardauth.HeaderPrincipalType, principalType)
	h.Set(forwardauth.HeaderPrincipalID, id)
}

func wantCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %v, got no error", want)
	}
	if got := connect.CodeOf(err); got != want {
		t.Fatalf("code = %v, want %v (err: %v)", got, want, err)
	}
}

func storedEvent(id, project string, at time.Time) auditchrepo.Event {
	return auditchrepo.Event{
		ID:             id,
		ProjectID:      project,
		OccurredAt:     at,
		RecordedAt:     at.Add(2 * time.Second),
		ActorType:      "operator",
		ActorID:        "user-9",
		Action:         "iam.rolebindings.create",
		ResourceType:   "role_binding",
		ResourceID:     "rb-1",
		Outcome:        "denied",
		RetentionClass: "90d",
		SourceService:  "iam-admin",
		TraceID:        "trace-1",
		RequestID:      "req-1",
		Metadata:       `{"k":"v"}`,
	}
}

func TestQueryServerImplementsTheAuditServiceHandler(t *testing.T) {
	var _ auditv1connect.AuditServiceHandler = (*QueryServer)(nil)
}

func TestListAuditEventsChecksAuditReadOnTheRequestedProject(t *testing.T) {
	// Arrange
	events := &fakeEventReader{}
	checker := &fakeChecker{allowed: true}
	srv := newQueryServerForTest(events, checker)
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	// Act
	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if checker.calls != 1 {
		t.Fatalf("CheckPermission calls = %d, want 1", checker.calls)
	}
	got := checker.gotReqs[0]
	if got.GetProjectId() != testProject || got.GetPermissionKey() != "audit.events.read" {
		t.Errorf("checked %q on project %q, want audit.events.read on %q", got.GetPermissionKey(), got.GetProjectId(), testProject)
	}
	if got.GetPrincipal().GetPrincipalId() != "user-1" || got.GetPrincipal().GetPrincipalType() != iamv1.PrincipalType_PRINCIPAL_TYPE_USER {
		t.Errorf("principal = %v, want user user-1", got.GetPrincipal())
	}
}

func TestListAuditEventsChecksServiceAccountCallersAsServiceAccounts(t *testing.T) {
	events := &fakeEventReader{}
	checker := &fakeChecker{allowed: true}
	srv := newQueryServerForTest(events, checker)
	req := &auditv1.ListAuditEventsRequest{ProjectId: testProject}
	setPrincipal(connecttest.Header(req), "service_account", "sa-1")

	if _, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}

	if got := checker.gotReqs[0].GetPrincipal().GetPrincipalType(); got != iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT {
		t.Errorf("principal type = %v, want service account", got)
	}
}

func TestListAuditEventsDeniesWithoutReadingWhenPermissionIsMissing(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: false})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if events.listCalls != 0 {
		t.Errorf("repository was read %d times for a denied caller", events.listCalls)
	}
}

func TestListAuditEventsFailsClosedWhenTheAuthzCheckErrors(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{err: errors.New("iam authz unreachable")})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if events.listCalls != 0 {
		t.Errorf("repository was read %d times although the check failed", events.listCalls)
	}
}

func TestListAuditEventsRejectsARequestWithoutACaller(t *testing.T) {
	events := &fakeEventReader{}
	checker := &fakeChecker{allowed: true}
	srv := newQueryServerForTest(events, checker)
	req := &auditv1.ListAuditEventsRequest{ProjectId: testProject} // no ForwardAuth headers

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeUnauthenticated)
	if checker.calls != 0 || events.listCalls != 0 {
		t.Errorf("an unauthenticated request reached authz (%d) or the repository (%d)", checker.calls, events.listCalls)
	}
}

func TestListAuditEventsRequiresAProjectID(t *testing.T) {
	events := &fakeEventReader{}
	checker := &fakeChecker{allowed: true}
	srv := newQueryServerForTest(events, checker)
	req := withUser(&auditv1.ListAuditEventsRequest{}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
	if checker.calls != 0 || events.listCalls != 0 {
		t.Errorf("an unscoped query reached authz (%d) or the repository (%d)", checker.calls, events.listCalls)
	}
}

func TestListAuditEventsAllowsTheInternalProjectLikeAnyOtherProject(t *testing.T) {
	// audit-log-design.md 3.4節 (追記 2026-09-22): the internal Project is no
	// longer special-cased by the tenant API - a caller holding audit.events.read
	// there (e.g. the bootstrap Operator, ADR-0025 Decision 1) reads it through
	// the ordinary ListAuditEvents path, same as any other project.
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testInternalProject}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if events.listCalls != 1 {
		t.Errorf("listCalls = %d, want 1", events.listCalls)
	}
}

func TestListAuditEventsDeniesTheInternalProjectWithoutPermission(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: false})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testInternalProject}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if events.listCalls != 0 {
		t.Errorf("internal project events were read %d times by a caller without permission", events.listCalls)
	}
}

func TestListAuditEventsValidatesOnlyAfterAuthorizing(t *testing.T) {
	// A caller without permission must not learn how the input is validated.
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: false})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject, PageToken: "%%%not-a-token"}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
}

func TestListAuditEventsPassesEveryFilterToTheRepository(t *testing.T) {
	// Arrange
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	req := withUser(&auditv1.ListAuditEventsRequest{
		ProjectId:    testProject,
		StartTime:    timestamppb.New(from),
		EndTime:      timestamppb.New(to),
		ActorId:      "user-9",
		ActorType:    auditv1.ActorType_ACTOR_TYPE_SERVICE_ACCOUNT,
		Action:       "iam.rolebindings.create",
		ResourceType: "role_binding",
		ResourceId:   "rb-1",
		Outcome:      auditv1.Outcome_OUTCOME_DENIED,
		PageSize:     25,
	}, "user-1")

	// Act
	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	want := auditchrepo.ListFilter{
		ProjectID:    testProject,
		From:         from,
		To:           to,
		ActorID:      "user-9",
		ActorType:    "service_account",
		Action:       "iam.rolebindings.create",
		ResourceType: "role_binding",
		ResourceID:   "rb-1",
		Outcome:      "denied",
		PageSize:     25,
	}
	if events.gotFilter.Cursor != nil {
		t.Errorf("cursor = %v, want none for a first page", events.gotFilter.Cursor)
	}
	events.gotFilter.Cursor = nil
	if events.gotFilter != want {
		t.Errorf("filter = %+v, want %+v", events.gotFilter, want)
	}
}

func TestListAuditEventsFiltersByOperatorActorType(t *testing.T) {
	// A tenant sees what operators did in its project by filtering on
	// actor_type (3.4節).
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.ListAuditEventsRequest{
		ProjectId: testProject,
		ActorType: auditv1.ActorType_ACTOR_TYPE_OPERATOR,
	}, "user-1")

	if _, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}

	if events.gotFilter.ActorType != "operator" {
		t.Errorf("actor_type filter = %q, want operator", events.gotFilter.ActorType)
	}
}

func TestListAuditEventsDoesNotFilterWhenOptionalFieldsAreUnset(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	if _, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req)); err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}

	f := events.gotFilter
	if !f.From.IsZero() || !f.To.IsZero() || f.ActorType != "" || f.Outcome != "" || f.ActorID != "" {
		t.Errorf("unset fields turned into filters: %+v", f)
	}
}

func TestListAuditEventsRejectsInvalidRequests(t *testing.T) {
	from := time.Date(2026, 9, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	tests := map[string]*auditv1.ListAuditEventsRequest{
		"unknown actor_type": {ProjectId: testProject, ActorType: auditv1.ActorType(99)},
		"unknown outcome":    {ProjectId: testProject, Outcome: auditv1.Outcome(99)},
		"from after to":      {ProjectId: testProject, StartTime: timestamppb.New(from), EndTime: timestamppb.New(to)},
		"negative page_size": {ProjectId: testProject, PageSize: -1},
		"malformed token":    {ProjectId: testProject, PageToken: "%%%not-a-token"},
		"token with no id":   {ProjectId: testProject, PageToken: encodeCursor(&auditchrepo.Cursor{OccurredAt: time.Now()})},
		// encodeCursor never produces these, and the last two could not be stored
		// in a DateTime64(3) column: refuse them here instead of at ClickHouse.
		"token with a signed time":       {ProjectId: testProject, PageToken: rawToken("+5." + testEventID)},
		"token with a zero-padded time":  {ProjectId: testProject, PageToken: rawToken("007." + testEventID)},
		"token with a negative time":     {ProjectId: testProject, PageToken: rawToken("-1." + testEventID)},
		"token with a time out of range": {ProjectId: testProject, PageToken: rawToken("9223372036854775807." + testEventID)},
	}
	for name, msg := range tests {
		t.Run(name, func(t *testing.T) {
			events := &fakeEventReader{}
			srv := newQueryServerForTest(events, &fakeChecker{allowed: true})

			_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(msg, "user-1")))

			wantCode(t, err, connect.CodeInvalidArgument)
			if events.listCalls != 0 {
				t.Errorf("repository was read for an invalid request")
			}
		})
	}
}

func TestListAuditEventsConvertsStoredEventsToProto(t *testing.T) {
	// Arrange
	at := time.Date(2026, 9, 21, 10, 30, 0, 123_000_000, time.UTC)
	events := &fakeEventReader{page: auditchrepo.Page{Events: []auditchrepo.Event{storedEvent(testEventID, testProject, at)}}}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	// Act
	resp, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if len(resp.GetEvents()) != 1 {
		t.Fatalf("events = %d, want 1", len(resp.GetEvents()))
	}
	got := resp.GetEvents()[0]
	if got.GetAuditEventId() != testEventID || got.GetProjectId() != testProject || got.GetActorId() != "user-9" ||
		got.GetAction() != "iam.rolebindings.create" || got.GetResourceType() != "role_binding" ||
		got.GetResourceId() != "rb-1" || got.GetSourceService() != "iam-admin" ||
		got.GetTraceId() != "trace-1" || got.GetRequestId() != "req-1" || got.GetMetadata() != `{"k":"v"}` {
		t.Errorf("event = %v", got)
	}
	if got.GetActorType() != auditv1.ActorType_ACTOR_TYPE_OPERATOR || got.GetOutcome() != auditv1.Outcome_OUTCOME_DENIED {
		t.Errorf("actor_type/outcome = %v/%v, want operator/denied", got.GetActorType(), got.GetOutcome())
	}
	if !got.GetOccurTime().AsTime().Equal(at) || !got.GetRecordTime().AsTime().Equal(at.Add(2*time.Second)) {
		t.Errorf("times = %v / %v", got.GetOccurTime().AsTime(), got.GetRecordTime().AsTime())
	}
}

func TestListAuditEventsReturnsAnEmptyTokenOnTheLastPage(t *testing.T) {
	events := &fakeEventReader{page: auditchrepo.Page{Events: []auditchrepo.Event{storedEvent(testEventID, testProject, time.Now())}}}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	resp, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	if resp.GetNextPageToken() != "" {
		t.Errorf("next_page_token = %q, want empty on the last page", resp.GetNextPageToken())
	}
}

func TestListAuditEventsPageTokenCarriesTheKeysetCursor(t *testing.T) {
	// Arrange: the first page ends at (at, testEventID).
	at := time.Date(2026, 9, 21, 10, 30, 0, 123_000_000, time.UTC)
	first := &fakeEventReader{page: auditchrepo.Page{
		Events: []auditchrepo.Event{storedEvent(testEventID, testProject, at)},
		Next:   &auditchrepo.Cursor{OccurredAt: at, ID: testEventID},
	}}
	srv := newQueryServerForTest(first, &fakeChecker{allowed: true})
	resp, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")))
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	token := resp.GetNextPageToken()
	if token == "" {
		t.Fatal("no next_page_token although the repository reported another page")
	}

	// Act: the caller sends the token back.
	second := &fakeEventReader{}
	srv = newQueryServerForTest(second, &fakeChecker{allowed: true})
	_, err = srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject, PageToken: token}, "user-1")))

	// Assert
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	c := second.gotFilter.Cursor
	if c == nil || !c.OccurredAt.Equal(at) || c.ID != testEventID {
		t.Errorf("cursor = %+v, want (%v, %s)", c, at, testEventID)
	}
}

func TestListAuditEventsHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{listErr: errors.New("clickhouse: dial tcp 10.0.0.7:9000: connection refused")}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

	_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
	if strings.Contains(err.Error(), "10.0.0.7") {
		t.Errorf("internal address leaked to the caller: %v", err)
	}
}

func TestListAuditEventsMapsRepositoryFailuresToConnectCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want connect.Code
	}{
		{"cursor the store refuses", fmt.Errorf("list: %w", auditchrepo.ErrInvalidCursor), connect.CodeInvalidArgument},
		{"client gave up", fmt.Errorf("list: %w", context.Canceled), connect.CodeCanceled},
		{"deadline passed", fmt.Errorf("list: %w", context.DeadlineExceeded), connect.CodeDeadlineExceeded},
		{"a missing project_id is a server bug, not the caller's", auditchrepo.ErrProjectIDRequired, connect.CodeInternal},
		{"anything else", errors.New("boom"), connect.CodeInternal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			events := &fakeEventReader{listErr: tc.err}
			srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
			req := withUser(&auditv1.ListAuditEventsRequest{ProjectId: testProject}, "user-1")

			_, err := srv.ListAuditEvents(connecttest.WithRequest(t, context.Background(), req))

			wantCode(t, err, tc.want)
		})
	}
}

func TestGetAuditEventRejectsAMalformedEventID(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: "not-a-ulid"}, "user-1")

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInvalidArgument)
	if events.getCalls != 0 {
		t.Errorf("repository was read for a malformed event id")
	}
}

func TestEventToProtoMapsUnknownStoredEnumsToUnspecified(t *testing.T) {
	e := storedEvent(testEventID, testProject, time.Now())
	e.ActorType, e.Outcome = "robot", "maybe"

	got := eventToProto(e)

	if got.GetActorType() != auditv1.ActorType_ACTOR_TYPE_UNSPECIFIED || got.GetOutcome() != auditv1.Outcome_OUTCOME_UNSPECIFIED {
		t.Errorf("actor_type/outcome = %v/%v, want unspecified for values this build does not know", got.GetActorType(), got.GetOutcome())
	}
}

func TestGetAuditEventChecksAuditReadAndReturnsTheEvent(t *testing.T) {
	// Arrange
	at := time.Date(2026, 9, 21, 10, 30, 0, 0, time.UTC)
	events := &fakeEventReader{event: storedEvent(testEventID, testProject, at)}
	checker := &fakeChecker{allowed: true}
	srv := newQueryServerForTest(events, checker)
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: testEventID}, "user-1")

	// Act
	resp, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GetAuditEvent: %v", err)
	}
	if resp.GetAuditEventId() != testEventID {
		t.Errorf("id = %q, want %q", resp.GetAuditEventId(), testEventID)
	}
	if got := checker.gotReqs[0]; got.GetProjectId() != testProject || got.GetPermissionKey() != "audit.events.read" {
		t.Errorf("checked %q on %q, want audit.events.read on %q", got.GetPermissionKey(), got.GetProjectId(), testProject)
	}
	if events.gotGetPID != testProject || events.gotGetID != testEventID {
		t.Errorf("repository asked for (%q, %q), want (%q, %q)", events.gotGetPID, events.gotGetID, testProject, testEventID)
	}
}

func TestGetAuditEventDeniesWithoutReadingWhenPermissionIsMissing(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: false})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: testEventID}, "user-1")

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if events.getCalls != 0 {
		t.Errorf("repository was read %d times for a denied caller", events.getCalls)
	}
}

func TestGetAuditEventRejectsARequestWithoutACaller(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), &auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: testEventID}))

	wantCode(t, err, connect.CodeUnauthenticated)
	if events.getCalls != 0 {
		t.Errorf("an unauthenticated request reached the repository")
	}
}

func TestGetAuditEventRequiresProjectAndEventIDs(t *testing.T) {
	tests := map[string]*auditv1.GetAuditEventRequest{
		"no project": {AuditEventId: testEventID},
		"no event":   {ProjectId: testProject},
	}
	for name, msg := range tests {
		t.Run(name, func(t *testing.T) {
			events := &fakeEventReader{}
			srv := newQueryServerForTest(events, &fakeChecker{allowed: true})

			_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), withUser(msg, "user-1")))

			wantCode(t, err, connect.CodeInvalidArgument)
			if events.getCalls != 0 {
				t.Errorf("repository was read for an invalid request")
			}
		})
	}
}

func TestGetAuditEventAllowsTheInternalProjectLikeAnyOtherProject(t *testing.T) {
	// audit-log-design.md 3.4節 (追記 2026-09-22): see the equivalent
	// ListAuditEvents test above.
	events := &fakeEventReader{event: auditchrepo.Event{ProjectID: testInternalProject, ID: testEventID}}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testInternalProject, AuditEventId: testEventID}, "user-1")

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("GetAuditEvent: %v", err)
	}
	if events.getCalls != 1 {
		t.Errorf("getCalls = %d, want 1", events.getCalls)
	}
}

func TestGetAuditEventDeniesTheInternalProjectWithoutPermission(t *testing.T) {
	events := &fakeEventReader{}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: false})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testInternalProject, AuditEventId: testEventID}, "user-1")

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodePermissionDenied)
	if events.getCalls != 0 {
		t.Errorf("internal project event was read by a caller without permission")
	}
}

func TestGetAuditEventReportsAnUnknownEventAsNotFound(t *testing.T) {
	// The repository reports another project's event as ErrNotFound, so the
	// caller cannot tell it apart from a missing one.
	events := &fakeEventReader{getErr: auditchrepo.ErrNotFound}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: testEventID}, "user-1")

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeNotFound)
}

func TestGetAuditEventNeverReturnsAnotherProjectsEvent(t *testing.T) {
	// Defense in depth: even if the repository handed back an event of a
	// different project, the caller's permission covers only the requested one.
	other := storedEvent(testEventID, "proj-other", time.Now())
	events := &fakeEventReader{event: other}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: testEventID}, "user-1")

	resp, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeNotFound)
	if resp != nil {
		t.Errorf("returned %v for another project's event", resp)
	}
}

func TestGetAuditEventHidesRepositoryErrorDetails(t *testing.T) {
	events := &fakeEventReader{getErr: errors.New("clickhouse: dial tcp 10.0.0.7:9000: connection refused")}
	srv := newQueryServerForTest(events, &fakeChecker{allowed: true})
	req := withUser(&auditv1.GetAuditEventRequest{ProjectId: testProject, AuditEventId: testEventID}, "user-1")

	_, err := srv.GetAuditEvent(connecttest.WithRequest(t, context.Background(), req))

	wantCode(t, err, connect.CodeInternal)
	if strings.Contains(err.Error(), "10.0.0.7") {
		t.Errorf("internal address leaked to the caller: %v", err)
	}
}
