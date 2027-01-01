package project_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockEnvironmentServer struct {
	projectv1.UnimplementedProjectServiceServer
	createEnvironment func(context.Context, *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error)
	listEnvironments  func(context.Context, *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error)
	deleteEnvironment func(context.Context, *projectv1.DeleteEnvironmentRequest) (*projectv1.DeleteEnvironmentResponse, error)
}

func (m *mockEnvironmentServer) CreateEnvironment(ctx context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
	return m.createEnvironment(ctx, req)
}

func (m *mockEnvironmentServer) ListEnvironments(ctx context.Context, req *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
	return m.listEnvironments(ctx, req)
}

func (m *mockEnvironmentServer) DeleteEnvironment(ctx context.Context, req *projectv1.DeleteEnvironmentRequest) (*projectv1.DeleteEnvironmentResponse, error) {
	return m.deleteEnvironment(ctx, req)
}

func TestCreateEnvironment_SendsProjectIDAndName(t *testing.T) {
	// Arrange
	var gotReq *projectv1.CreateEnvironmentRequest
	mock := &mockEnvironmentServer{
		createEnvironment: func(_ context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
			gotReq = req
			return &projectv1.Environment{EnvironmentId: "e1", ProjectId: req.ProjectId, Name: req.Name}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.CreateEnvironment(context.Background(), &projectv1.CreateEnvironmentRequest{ProjectId: "p1", Name: "staging"})

	// Assert
	if err != nil {
		t.Fatalf("CreateEnvironment: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.Name != "staging" {
		t.Errorf("server received %+v, want ProjectId=p1 Name=staging", gotReq)
	}
	if got.EnvironmentId != "e1" {
		t.Errorf("CreateEnvironment().Id = %q, want %q", got.EnvironmentId, "e1")
	}
}

func TestListEnvironments_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*projectv1.ListEnvironmentsResponse{
		"":     {Environments: []*projectv1.Environment{{EnvironmentId: "e1"}}, NextPageToken: "next"},
		"next": {Environments: []*projectv1.Environment{{EnvironmentId: "e2"}}, NextPageToken: ""},
	}
	mock := &mockEnvironmentServer{
		listEnvironments: func(_ context.Context, req *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for e, err := range client.ListEnvironments(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListEnvironments: %v", err)
		}
		ids = append(ids, e.EnvironmentId)
	}

	// Assert
	if want := []string{"e1", "e2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListEnvironments() yielded %v, want %v", ids, want)
	}
}

func TestListEnvironments_SendsProjectID(t *testing.T) {
	// Arrange
	var gotProjectID string
	mock := &mockEnvironmentServer{
		listEnvironments: func(_ context.Context, req *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
			gotProjectID = req.ProjectId
			return &projectv1.ListEnvironmentsResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	for _, err := range client.ListEnvironments(context.Background(), "p1") {
		if err != nil {
			t.Fatalf("ListEnvironments: %v", err)
		}
	}

	// Assert
	if gotProjectID != "p1" {
		t.Errorf("server received ProjectId = %q, want %q", gotProjectID, "p1")
	}
}

func TestListEnvironments_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockEnvironmentServer{
		listEnvironments: func(context.Context, *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotErr error
	for _, err := range client.ListEnvironments(context.Background(), "p1") {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}

func TestDeleteEnvironment_SendsProjectAndEnvironmentID(t *testing.T) {
	// Arrange
	var gotReq *projectv1.DeleteEnvironmentRequest
	mock := &mockEnvironmentServer{
		deleteEnvironment: func(_ context.Context, req *projectv1.DeleteEnvironmentRequest) (*projectv1.DeleteEnvironmentResponse, error) {
			gotReq = req
			return &projectv1.DeleteEnvironmentResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteEnvironment: %v", err)
	}
	if gotReq.ProjectId != "p1" {
		t.Errorf("server received ProjectId = %q, want %q", gotReq.ProjectId, "p1")
	}
	if gotReq.EnvironmentId != "e1" {
		t.Errorf("server received EnvironmentId = %q, want %q", gotReq.EnvironmentId, "e1")
	}
}

func TestDeleteEnvironment_PropagatesError(t *testing.T) {
	// Arrange
	mock := &mockEnvironmentServer{
		deleteEnvironment: func(context.Context, *projectv1.DeleteEnvironmentRequest) (*projectv1.DeleteEnvironmentResponse, error) {
			return nil, status.Error(codes.NotFound, "no such environment")
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DeleteEnvironment(context.Background(), "p1", "e1")

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Errorf("status.Code(err) = %v, want NotFound", status.Code(err))
	}
}
