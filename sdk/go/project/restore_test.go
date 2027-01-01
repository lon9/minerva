package project_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockLookupServer struct {
	projectv1.UnimplementedProjectServiceServer
	undeleteProject       func(context.Context, *projectv1.UndeleteProjectRequest) (*projectv1.Project, error)
	getEnvironment        func(context.Context, *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error)
	listAvailableServices func(context.Context, *projectv1.ListAvailableServicesRequest) (*projectv1.ListAvailableServicesResponse, error)
}

func (m *mockLookupServer) UndeleteProject(ctx context.Context, req *projectv1.UndeleteProjectRequest) (*projectv1.Project, error) {
	return m.undeleteProject(ctx, req)
}

func (m *mockLookupServer) GetEnvironment(ctx context.Context, req *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
	return m.getEnvironment(ctx, req)
}

func (m *mockLookupServer) ListAvailableServices(ctx context.Context, req *projectv1.ListAvailableServicesRequest) (*projectv1.ListAvailableServicesResponse, error) {
	return m.listAvailableServices(ctx, req)
}

func TestUndeleteProject_SendsProjectIDAndReturnsProject(t *testing.T) {
	// Arrange
	var gotReq *projectv1.UndeleteProjectRequest
	client := newTestClient(t, &mockLookupServer{
		undeleteProject: func(_ context.Context, req *projectv1.UndeleteProjectRequest) (*projectv1.Project, error) {
			gotReq = req
			return &projectv1.Project{ProjectId: req.ProjectId}, nil
		},
	})

	// Act
	got, err := client.UndeleteProject(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("UndeleteProject: %v", err)
	}
	if gotReq.ProjectId != "p1" || got.ProjectId != "p1" {
		t.Errorf("request = %+v, project = %+v, want ProjectId p1", gotReq, got)
	}
}

func TestUndeleteProject_PropagatesServerError(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockLookupServer{
		undeleteProject: func(context.Context, *projectv1.UndeleteProjectRequest) (*projectv1.Project, error) {
			return nil, status.Error(codes.FailedPrecondition, "grace period ended")
		},
	})

	// Act
	_, err := client.UndeleteProject(context.Background(), "p1")

	// Assert
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("code = %v, want FailedPrecondition", status.Code(err))
	}
}

func TestGetEnvironment_SendsProjectAndEnvironmentID(t *testing.T) {
	// Arrange
	var gotReq *projectv1.GetEnvironmentRequest
	client := newTestClient(t, &mockLookupServer{
		getEnvironment: func(_ context.Context, req *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
			gotReq = req
			return &projectv1.Environment{EnvironmentId: req.EnvironmentId, ProjectId: req.ProjectId}, nil
		},
	})

	// Act
	got, err := client.GetEnvironment(context.Background(), "p1", "e1")

	// Assert
	if err != nil {
		t.Fatalf("GetEnvironment: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.EnvironmentId != "e1" || got.EnvironmentId != "e1" {
		t.Errorf("request = %+v, env = %+v", gotReq, got)
	}
}

func TestListAvailableServices_ReturnsServices(t *testing.T) {
	// Arrange
	var gotReq *projectv1.ListAvailableServicesRequest
	client := newTestClient(t, &mockLookupServer{
		listAvailableServices: func(_ context.Context, req *projectv1.ListAvailableServicesRequest) (*projectv1.ListAvailableServicesResponse, error) {
			gotReq = req
			return &projectv1.ListAvailableServicesResponse{Services: []*projectv1.AvailableService{{ServiceName: "build"}}}, nil
		},
	})

	// Act
	got, err := client.ListAvailableServices(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("ListAvailableServices: %v", err)
	}
	if gotReq.ProjectId != "p1" || len(got) != 1 || got[0].ServiceName != "build" {
		t.Errorf("request = %+v, services = %+v", gotReq, got)
	}
}
