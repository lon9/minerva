package audit_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

type fakeAuditServer struct {
	auditv1.UnimplementedAuditServiceServer

	gotListReq *auditv1.ListAuditEventsRequest
	gotGetReq  *auditv1.GetAuditEventRequest
	listErr    error
	getErr     error
}

func (f *fakeAuditServer) ListAuditEvents(ctx context.Context, req *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error) {
	f.gotListReq = req
	if f.listErr != nil {
		return nil, f.listErr
	}
	return &auditv1.ListAuditEventsResponse{Events: []*auditv1.AuditEvent{
		{AuditEventId: "evt-1", ProjectId: req.ProjectId, ActorType: auditv1.ActorType_ACTOR_TYPE_USER, ActorId: "user-1", Action: "iam.rolebindings.create", Outcome: auditv1.Outcome_OUTCOME_SUCCESS},
	}}, nil
}

func (f *fakeAuditServer) GetAuditEvent(ctx context.Context, req *auditv1.GetAuditEventRequest) (*auditv1.AuditEvent, error) {
	f.gotGetReq = req
	if f.getErr != nil {
		return nil, f.getErr
	}
	return &auditv1.AuditEvent{AuditEventId: req.AuditEventId, ProjectId: req.ProjectId, Action: "iam.rolebindings.create"}, nil
}

func TestAuditList_RendersResultsAndSendsFilters(t *testing.T) {
	// Arrange
	fake := &fakeAuditServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "list",
		"--project", "proj-1",
		"--actor-type", "user",
		"--outcome", "success",
		"--start", "2026-09-01T00:00:00Z",
		"--end", "2026-09-22T00:00:00Z",
	)

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotListReq.ProjectId != "proj-1" {
		t.Errorf("ListAuditEvents saw ProjectId = %q, want proj-1", fake.gotListReq.ProjectId)
	}
	if fake.gotListReq.ActorType != auditv1.ActorType_ACTOR_TYPE_USER {
		t.Errorf("ListAuditEvents saw ActorType = %v, want ACTOR_TYPE_USER", fake.gotListReq.ActorType)
	}
	if fake.gotListReq.Outcome != auditv1.Outcome_OUTCOME_SUCCESS {
		t.Errorf("ListAuditEvents saw Outcome = %v, want OUTCOME_SUCCESS", fake.gotListReq.Outcome)
	}
	if fake.gotListReq.StartTime == nil || fake.gotListReq.EndTime == nil {
		t.Errorf("ListAuditEvents saw StartTime/EndTime = %v/%v, want both set", fake.gotListReq.StartTime, fake.gotListReq.EndTime)
	}
	if !strings.Contains(stdout.String(), "evt-1") {
		t.Errorf("output = %q, want the listed event", stdout.String())
	}
}

func TestAuditList_RejectsUnknownActorType(t *testing.T) {
	// Arrange
	fake := &fakeAuditServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "list", "--project", "proj-1", "--actor-type", "robot")

	// Assert
	if err == nil {
		t.Fatal("execAuditCommand(list, unknown actor-type): want error, got nil")
	}
	if fake.gotListReq != nil {
		t.Error("ListAuditEvents was called despite an invalid --actor-type")
	}
}

func TestAuditList_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeAuditServer{listErr: status.Error(codes.PermissionDenied, "no audit.read")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "list", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("execAuditCommand(list, permission denied): want error, got nil")
	}
}

func TestAuditGet_PrintsEvent(t *testing.T) {
	// Arrange
	fake := &fakeAuditServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "get", "evt-1", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execAuditCommand: %v", err)
	}
	if fake.gotGetReq.ProjectId != "proj-1" || fake.gotGetReq.AuditEventId != "evt-1" {
		t.Errorf("GetAuditEvent saw %+v, want ProjectId=proj-1 EventId=evt-1", fake.gotGetReq)
	}
	if !strings.Contains(stdout.String(), "evt-1") {
		t.Errorf("output = %q, want the event's id", stdout.String())
	}
}

func TestAuditGet_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeAuditServer{getErr: status.Error(codes.NotFound, "no such event")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execAuditCommand(t, f, stdout, "audit", "get", "evt-1", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("execAuditCommand(get, not found): want error, got nil")
	}
}
