package project_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type mockProjectServer struct {
	projectv1.UnimplementedProjectServiceServer
	createProject func(context.Context, *projectv1.CreateProjectRequest) (*projectv1.Project, error)
	getProject    func(context.Context, *projectv1.GetProjectRequest) (*projectv1.Project, error)
	listProjects  func(context.Context, *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error)
	deleteProject func(context.Context, *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error)
}

func (m *mockProjectServer) CreateProject(ctx context.Context, req *projectv1.CreateProjectRequest) (*projectv1.Project, error) {
	return m.createProject(ctx, req)
}

func (m *mockProjectServer) GetProject(ctx context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	return m.getProject(ctx, req)
}

func (m *mockProjectServer) ListProjects(ctx context.Context, req *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
	return m.listProjects(ctx, req)
}

func (m *mockProjectServer) DeleteProject(ctx context.Context, req *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
	return m.deleteProject(ctx, req)
}

func TestCreateProject_SendsName(t *testing.T) {
	// Arrange
	var gotReq *projectv1.CreateProjectRequest
	mock := &mockProjectServer{
		createProject: func(_ context.Context, req *projectv1.CreateProjectRequest) (*projectv1.Project, error) {
			gotReq = req
			return &projectv1.Project{ProjectId: "p1", Name: req.Name}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.CreateProject(context.Background(), "acme", "org-1")

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if gotReq.Name != "acme" {
		t.Errorf("server received Name = %q, want %q", gotReq.Name, "acme")
	}
	if gotReq.OrganizationId != "org-1" {
		t.Errorf("server received OrganizationId = %q, want %q", gotReq.OrganizationId, "org-1")
	}
	if got.ProjectId != "p1" {
		t.Errorf("CreateProject().Id = %q, want %q", got.ProjectId, "p1")
	}
}

func TestGetProject_SendsProjectID(t *testing.T) {
	// Arrange
	mock := &mockProjectServer{
		getProject: func(_ context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
			return &projectv1.Project{ProjectId: req.ProjectId}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GetProject(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if got.ProjectId != "p1" {
		t.Errorf("GetProject().Id = %q, want %q", got.ProjectId, "p1")
	}
}

func TestListProjects_IteratesAllPages(t *testing.T) {
	// Arrange
	pages := map[string]*projectv1.ListProjectsResponse{
		"":     {Projects: []*projectv1.Project{{ProjectId: "p1"}}, NextPageToken: "next"},
		"next": {Projects: []*projectv1.Project{{ProjectId: "p2"}}, NextPageToken: ""},
	}
	mock := &mockProjectServer{
		listProjects: func(_ context.Context, req *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
			return pages[req.PageToken], nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var ids []string
	for p, err := range client.ListProjects(context.Background()) {
		if err != nil {
			t.Fatalf("ListProjects: %v", err)
		}
		ids = append(ids, p.ProjectId)
	}

	// Assert
	if want := []string{"p1", "p2"}; len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ListProjects() yielded %v, want %v", ids, want)
	}
}

func TestListProjects_PropagatesFetchError(t *testing.T) {
	// Arrange
	mock := &mockProjectServer{
		listProjects: func(context.Context, *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
			return nil, status.Error(codes.Internal, "boom")
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotErr error
	for _, err := range client.ListProjects(context.Background()) {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.Internal {
		t.Errorf("status.Code(err) = %v, want Internal", status.Code(gotErr))
	}
}

func TestDeleteProject_SendsProjectID(t *testing.T) {
	// Arrange
	var gotReq *projectv1.DeleteProjectRequest
	mock := &mockProjectServer{
		deleteProject: func(_ context.Context, req *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
			gotReq = req
			return &projectv1.DeleteProjectResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DeleteProject(context.Background(), "p1")

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if gotReq.ProjectId != "p1" {
		t.Errorf("server received ProjectId = %q, want %q", gotReq.ProjectId, "p1")
	}
}

func TestDeleteProject_PropagatesError(t *testing.T) {
	// Arrange
	mock := &mockProjectServer{
		deleteProject: func(context.Context, *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "no project.delete")
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.DeleteProject(context.Background(), "p1")

	// Assert
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("status.Code(err) = %v, want PermissionDenied", status.Code(err))
	}
}
