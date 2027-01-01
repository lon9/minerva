package release_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	releasev1 "github.com/lon9/minerva/proto/paas/release/v1"
)

type mockReleaseServer struct {
	releasev1.UnimplementedReleaseServiceServer
	createRelease   func(context.Context, *releasev1.CreateReleaseRequest) (*releasev1.Release, error)
	getRelease      func(context.Context, *releasev1.GetReleaseRequest) (*releasev1.Release, error)
	listReleases    func(context.Context, *releasev1.ListReleasesRequest) (*releasev1.ListReleasesResponse, error)
	promoteRelease  func(context.Context, *releasev1.PromoteReleaseRequest) (*releasev1.Release, error)
	rollbackRelease func(context.Context, *releasev1.RollbackReleaseRequest) (*releasev1.Release, error)
}

func (m *mockReleaseServer) CreateRelease(ctx context.Context, req *releasev1.CreateReleaseRequest) (*releasev1.Release, error) {
	return m.createRelease(ctx, req)
}

func (m *mockReleaseServer) GetRelease(ctx context.Context, req *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
	return m.getRelease(ctx, req)
}

func (m *mockReleaseServer) ListReleases(ctx context.Context, req *releasev1.ListReleasesRequest) (*releasev1.ListReleasesResponse, error) {
	return m.listReleases(ctx, req)
}

func (m *mockReleaseServer) PromoteRelease(ctx context.Context, req *releasev1.PromoteReleaseRequest) (*releasev1.Release, error) {
	return m.promoteRelease(ctx, req)
}

func (m *mockReleaseServer) RollbackRelease(ctx context.Context, req *releasev1.RollbackReleaseRequest) (*releasev1.Release, error) {
	return m.rollbackRelease(ctx, req)
}

func TestCreateRelease_SendsRequestAndReturnsRelease(t *testing.T) {
	// Arrange
	var gotReq *releasev1.CreateReleaseRequest
	mock := &mockReleaseServer{
		createRelease: func(_ context.Context, req *releasev1.CreateReleaseRequest) (*releasev1.Release, error) {
			gotReq = req
			return &releasev1.Release{ReleaseId: "r-1", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "AwaitingPromotion"}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	r, err := client.CreateRelease(context.Background(), &releasev1.CreateReleaseRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", ApplicationId: "app-1", BuildId: "b-1",
		Container: &releasev1.Container{Port: 8080},
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateRelease: %v", err)
	}
	if gotReq.BuildId != "b-1" || gotReq.Container.GetPort() != 8080 {
		t.Errorf("request = %+v", gotReq)
	}
	if r.ReleaseId != "r-1" {
		t.Errorf("ReleaseId = %q, want r-1", r.ReleaseId)
	}
}

func TestGetRelease_SendsIdentifiersAndPropagatesNotFound(t *testing.T) {
	// Arrange
	var gotReq *releasev1.GetReleaseRequest
	mock := &mockReleaseServer{
		getRelease: func(_ context.Context, req *releasev1.GetReleaseRequest) (*releasev1.Release, error) {
			gotReq = req
			return nil, status.Error(codes.NotFound, "no such release")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.GetRelease(context.Background(), "p-1", "env-1", "r-1")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Fatalf("code = %v, want NotFound (err=%v)", status.Code(err), err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.ReleaseId != "r-1" {
		t.Errorf("request = %+v", gotReq)
	}
}

func TestListReleases_FollowsPageTokensAndFiltersByApplication(t *testing.T) {
	// Arrange
	var gotApps []string
	mock := &mockReleaseServer{
		listReleases: func(_ context.Context, req *releasev1.ListReleasesRequest) (*releasev1.ListReleasesResponse, error) {
			gotApps = append(gotApps, req.ApplicationId)
			if req.PageToken == "" {
				return &releasev1.ListReleasesResponse{Releases: []*releasev1.Release{{ReleaseId: "r-1"}}, NextPageToken: "next"}, nil
			}
			return &releasev1.ListReleasesResponse{Releases: []*releasev1.Release{{ReleaseId: "r-2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for r, err := range client.ListReleases(context.Background(), "p-1", "env-1", "app-1") {
		if err != nil {
			t.Fatalf("ListReleases: %v", err)
		}
		ids = append(ids, r.ReleaseId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "r-1" || ids[1] != "r-2" {
		t.Errorf("ids = %v, want [r-1 r-2]", ids)
	}
	for _, a := range gotApps {
		if a != "app-1" {
			t.Errorf("application filter = %q on a page, want app-1", a)
		}
	}
}

func TestPromoteRelease_SendsIdentifiers(t *testing.T) {
	// Arrange
	var gotReq *releasev1.PromoteReleaseRequest
	mock := &mockReleaseServer{
		promoteRelease: func(_ context.Context, req *releasev1.PromoteReleaseRequest) (*releasev1.Release, error) {
			gotReq = req
			return &releasev1.Release{ReleaseId: req.ReleaseId, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "RollingOut"}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	r, err := client.PromoteRelease(context.Background(), "p-1", "env-1", "r-1")

	// Assert
	if err != nil {
		t.Fatalf("PromoteRelease: %v", err)
	}
	if gotReq.ProjectId != "p-1" || gotReq.EnvironmentId != "env-1" || gotReq.ReleaseId != "r-1" {
		t.Errorf("request = %+v", gotReq)
	}
	if r.GetStatus().GetReason() != "RollingOut" {
		t.Errorf("Status = %v", r.GetStatus())
	}
}

func TestRollbackRelease_PropagatesFailedPrecondition(t *testing.T) {
	// Arrange
	var gotReq *releasev1.RollbackReleaseRequest
	mock := &mockReleaseServer{
		rollbackRelease: func(_ context.Context, req *releasev1.RollbackReleaseRequest) (*releasev1.Release, error) {
			gotReq = req
			return nil, status.Error(codes.FailedPrecondition, "never active")
		},
	}
	client := newTestClient(t, mock)

	// Act
	_, err := client.RollbackRelease(context.Background(), "p-1", "env-1", "r-1")

	// Assert
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition (err=%v)", status.Code(err), err)
	}
	if gotReq.ReleaseId != "r-1" {
		t.Errorf("request = %+v", gotReq)
	}
}
