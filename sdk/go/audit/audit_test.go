package audit_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/sdk/go/audit"
)

type mockAuditServer struct {
	auditv1.UnimplementedAuditServiceServer
	listAuditEvents       func(context.Context, *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error)
	getAuditEvent         func(context.Context, *auditv1.GetAuditEventRequest) (*auditv1.AuditEvent, error)
	getRetentionPolicy    func(context.Context, *auditv1.GetRetentionPolicyRequest) (*auditv1.RetentionPolicy, error)
	updateRetentionPolicy func(context.Context, *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error)
	getArchiveSigningKeys func(context.Context, *auditv1.GetArchiveSigningKeysRequest) (*auditv1.GetArchiveSigningKeysResponse, error)
}

func (m *mockAuditServer) GetArchiveSigningKeys(ctx context.Context, req *auditv1.GetArchiveSigningKeysRequest) (*auditv1.GetArchiveSigningKeysResponse, error) {
	return m.getArchiveSigningKeys(ctx, req)
}

func (m *mockAuditServer) ListAuditEvents(ctx context.Context, req *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error) {
	return m.listAuditEvents(ctx, req)
}

func (m *mockAuditServer) GetAuditEvent(ctx context.Context, req *auditv1.GetAuditEventRequest) (*auditv1.AuditEvent, error) {
	return m.getAuditEvent(ctx, req)
}

func (m *mockAuditServer) GetRetentionPolicy(ctx context.Context, req *auditv1.GetRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	return m.getRetentionPolicy(ctx, req)
}

func (m *mockAuditServer) UpdateRetentionPolicy(ctx context.Context, req *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	return m.updateRetentionPolicy(ctx, req)
}

func TestListAuditEvents_IteratesAllPagesAndSendsFilters(t *testing.T) {
	// Arrange
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	var gotReqs []*auditv1.ListAuditEventsRequest
	pages := map[string]*auditv1.ListAuditEventsResponse{
		"":     {Events: []*auditv1.AuditEvent{{AuditEventId: "e1"}}, NextPageToken: "next"},
		"next": {Events: []*auditv1.AuditEvent{{AuditEventId: "e2"}}, NextPageToken: ""},
	}
	mock := &mockAuditServer{
		listAuditEvents: func(_ context.Context, req *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error) {
			gotReqs = append(gotReqs, req)
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for e, err := range client.ListAuditEvents(context.Background(), audit.ListAuditEventsFilter{
		ProjectID: "proj-1",
		Start:     from,
		End:       to,
		ActorID:   "user-1",
		ActorType: auditv1.ActorType_ACTOR_TYPE_USER,
		Outcome:   auditv1.Outcome_OUTCOME_DENIED,
	}) {
		if err != nil {
			t.Fatalf("ListAuditEvents: %v", err)
		}
		ids = append(ids, e.AuditEventId)
	}

	// Assert
	if want := []string{"e1", "e2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListAuditEvents() yielded %v, want %v", ids, want)
	}
	if len(gotReqs) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(gotReqs))
	}
	first := gotReqs[0]
	if first.ProjectId != "proj-1" || first.ActorId != "user-1" {
		t.Errorf("first request = %+v, want ProjectId=proj-1 ActorId=user-1", first)
	}
	if first.ActorType != auditv1.ActorType_ACTOR_TYPE_USER {
		t.Errorf("first request ActorType = %v, want ACTOR_TYPE_USER", first.ActorType)
	}
	if first.Outcome != auditv1.Outcome_OUTCOME_DENIED {
		t.Errorf("first request Outcome = %v, want OUTCOME_DENIED", first.Outcome)
	}
	if !first.StartTime.AsTime().Equal(from) || !first.EndTime.AsTime().Equal(to) {
		t.Errorf("first request Start/End = %v/%v, want %v/%v", first.StartTime.AsTime(), first.EndTime.AsTime(), from, to)
	}
	if gotReqs[1].PageToken != "next" {
		t.Errorf("second request PageToken = %q, want %q", gotReqs[1].PageToken, "next")
	}
}

func TestListAuditEvents_OmitsStartEndWhenUnset(t *testing.T) {
	// Arrange
	var gotReq *auditv1.ListAuditEventsRequest
	mock := &mockAuditServer{
		listAuditEvents: func(_ context.Context, req *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error) {
			gotReq = req
			return &auditv1.ListAuditEventsResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	for _, err := range client.ListAuditEvents(context.Background(), audit.ListAuditEventsFilter{ProjectID: "proj-1"}) {
		if err != nil {
			t.Fatalf("ListAuditEvents: %v", err)
		}
	}

	// Assert
	if gotReq.StartTime != nil || gotReq.EndTime != nil {
		t.Errorf("request Start/End = %v/%v, want both nil", gotReq.StartTime, gotReq.EndTime)
	}
}

func TestListAuditEvents_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockAuditServer{
		listAuditEvents: func(context.Context, *auditv1.ListAuditEventsRequest) (*auditv1.ListAuditEventsResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no audit.read")
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotErr error
	for _, err := range client.ListAuditEvents(context.Background(), audit.ListAuditEventsFilter{ProjectID: "proj-1"}) {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.PermissionDenied {
		t.Errorf("status.Code(err) = %v, want PermissionDenied", status.Code(gotErr))
	}
}

func TestGetAuditEvent_SendsProjectIDAndEventID(t *testing.T) {
	// Arrange
	var gotReq *auditv1.GetAuditEventRequest
	mock := &mockAuditServer{
		getAuditEvent: func(_ context.Context, req *auditv1.GetAuditEventRequest) (*auditv1.AuditEvent, error) {
			gotReq = req
			return &auditv1.AuditEvent{AuditEventId: req.AuditEventId, ProjectId: req.ProjectId}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GetAuditEvent(context.Background(), "proj-1", "evt-1")

	// Assert
	if err != nil {
		t.Fatalf("GetAuditEvent: %v", err)
	}
	if gotReq.ProjectId != "proj-1" || gotReq.AuditEventId != "evt-1" {
		t.Errorf("server received %+v, want ProjectId=proj-1 EventId=evt-1", gotReq)
	}
	if got.AuditEventId != "evt-1" {
		t.Errorf("GetAuditEvent().Id = %q, want %q", got.AuditEventId, "evt-1")
	}
}

func TestGetAuditEvent_PropagatesError(t *testing.T) {
	// Arrange
	mock := &mockAuditServer{
		getAuditEvent: func(context.Context, *auditv1.GetAuditEventRequest) (*auditv1.AuditEvent, error) {
			return nil, status.Error(codes.NotFound, "no such event")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.GetAuditEvent(context.Background(), "proj-1", "evt-1")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("status.Code(err) = %v, want NotFound", status.Code(err))
	}
}

func TestGetRetentionPolicy_SendsProjectID(t *testing.T) {
	// Arrange
	mock := &mockAuditServer{
		getRetentionPolicy: func(_ context.Context, req *auditv1.GetRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
			return &auditv1.RetentionPolicy{ProjectId: req.ProjectId, RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GetRetentionPolicy(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("GetRetentionPolicy: %v", err)
	}
	if got.ProjectId != "proj-1" || got.RetentionClass != auditv1.RetentionClass_RETENTION_CLASS_90D {
		t.Errorf("GetRetentionPolicy() = %+v, want ProjectId=proj-1 RetentionClass=90D", got)
	}
}

func TestUpdateRetentionPolicy_SendsAllFields(t *testing.T) {
	// Arrange
	var gotReq *auditv1.UpdateRetentionPolicyRequest
	mock := &mockAuditServer{
		updateRetentionPolicy: func(_ context.Context, req *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
			gotReq = req
			return &auditv1.RetentionPolicy{ProjectId: req.ProjectId, RetentionClass: req.GetResource().GetRetentionClass(), ArchiveEnabled: req.GetResource().GetArchiveEnabled()}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.UpdateRetentionPolicy(context.Background(), audit.UpdateRetentionPolicyParams{
		ProjectID:             "proj-1",
		RetentionClass:        auditv1.RetentionClass_RETENTION_CLASS_30D,
		ArchiveEnabled:        false,
		ConfirmArchiveDisable: "proj-1",
	})

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if gotReq.ProjectId != "proj-1" || gotReq.Resource.RetentionClass != auditv1.RetentionClass_RETENTION_CLASS_30D || gotReq.Resource.ArchiveEnabled != false || gotReq.ConfirmArchiveDisable != "proj-1" {
		t.Errorf("server received %+v, want ProjectId=proj-1 RetentionClass=30D ArchiveEnabled=false ConfirmArchiveDisable=proj-1", gotReq)
	}
	if got.RetentionClass != auditv1.RetentionClass_RETENTION_CLASS_30D {
		t.Errorf("UpdateRetentionPolicy().RetentionClass = %v, want 30D", got.RetentionClass)
	}
}

func TestUpdateRetentionPolicy_PropagatesError(t *testing.T) {
	// Arrange
	mock := &mockAuditServer{
		updateRetentionPolicy: func(context.Context, *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
			return nil, status.Error(codes.InvalidArgument, "confirm_archive_disable required")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.UpdateRetentionPolicy(context.Background(), audit.UpdateRetentionPolicyParams{ProjectID: "proj-1"})

	// Assert
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("status.Code(err) = %v, want InvalidArgument", status.Code(err))
	}
}

func TestUpdateRetentionPolicy_SendsArchiveBucket(t *testing.T) {
	// Arrange
	var gotReq *auditv1.UpdateRetentionPolicyRequest
	mock := &mockAuditServer{
		updateRetentionPolicy: func(_ context.Context, req *auditv1.UpdateRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
			gotReq = req
			return &auditv1.RetentionPolicy{ProjectId: req.ProjectId, ArchiveEnabled: req.GetResource().GetArchiveEnabled(), ArchiveBucket: req.GetResource().GetArchiveBucket()}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.UpdateRetentionPolicy(context.Background(), audit.UpdateRetentionPolicyParams{
		ProjectID:      "proj-1",
		RetentionClass: auditv1.RetentionClass_RETENTION_CLASS_90D,
		ArchiveEnabled: true,
		ArchiveBucket:  "audit-archive",
	})

	// Assert
	if err != nil {
		t.Fatalf("UpdateRetentionPolicy: %v", err)
	}
	if gotReq.Resource.ArchiveBucket != "audit-archive" {
		t.Errorf("server received ArchiveBucket = %q, want audit-archive", gotReq.Resource.ArchiveBucket)
	}
	if got.ArchiveBucket != "audit-archive" {
		t.Errorf("UpdateRetentionPolicy().ArchiveBucket = %q, want audit-archive", got.ArchiveBucket)
	}
}

func TestGetArchiveSigningKeys_SendsProjectIDAndReturnsKeysInOrder(t *testing.T) {
	// Arrange
	var gotReq *auditv1.GetArchiveSigningKeysRequest
	mock := &mockAuditServer{
		getArchiveSigningKeys: func(_ context.Context, req *auditv1.GetArchiveSigningKeysRequest) (*auditv1.GetArchiveSigningKeysResponse, error) {
			gotReq = req
			return &auditv1.GetArchiveSigningKeysResponse{Keys: []*auditv1.ArchiveSigningKey{
				{KeyId: "ed25519-old", PublicKeyPem: "old-pem"},
				{KeyId: "ed25519-new", PublicKeyPem: "new-pem"},
			}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GetArchiveSigningKeys(context.Background(), "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("GetArchiveSigningKeys: %v", err)
	}
	if gotReq.ProjectId != "proj-1" {
		t.Errorf("request project_id = %q, want proj-1", gotReq.ProjectId)
	}
	if len(got) != 2 || got[0].KeyId != "ed25519-old" || got[1].PublicKeyPem != "new-pem" {
		t.Errorf("keys = %v, want the server's two keys in order", got)
	}
}
