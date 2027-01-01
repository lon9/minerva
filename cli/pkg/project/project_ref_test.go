package project_test

import (
	"context"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const namedProjectID = "7b1d2c34-5e6f-4a78-9b0c-1d2e3f4a5b6c"

type fakeNamedProjectServer struct {
	projectv1.UnimplementedProjectServiceServer

	gotGet, gotDelete, gotUndelete, gotUpdate string
}

func (f *fakeNamedProjectServer) ListProjects(context.Context, *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
	return &projectv1.ListProjectsResponse{Projects: []*projectv1.Project{{ProjectId: namedProjectID, Name: "acme"}}}, nil
}

func (f *fakeNamedProjectServer) GetProject(_ context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	f.gotGet = req.ProjectId
	return &projectv1.Project{ProjectId: req.ProjectId, Name: "acme"}, nil
}

func (f *fakeNamedProjectServer) DeleteProject(_ context.Context, req *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
	f.gotDelete = req.ProjectId
	return &projectv1.DeleteProjectResponse{}, nil
}

func (f *fakeNamedProjectServer) UndeleteProject(_ context.Context, req *projectv1.UndeleteProjectRequest) (*projectv1.Project, error) {
	f.gotUndelete = req.ProjectId
	return &projectv1.Project{ProjectId: req.ProjectId, Name: "acme"}, nil
}

func (f *fakeNamedProjectServer) UpdateProject(_ context.Context, req *projectv1.UpdateProjectRequest) (*projectv1.Project, error) {
	f.gotUpdate = req.ProjectId
	return &projectv1.Project{ProjectId: req.ProjectId, Name: req.GetResource().GetName()}, nil
}

func TestProjectCommands_AcceptAProjectName(t *testing.T) {
	tests := []struct {
		name string
		args []string
		got  func(*fakeNamedProjectServer) string
	}{
		{"get", []string{"project", "get", "acme"}, func(s *fakeNamedProjectServer) string { return s.gotGet }},
		{"delete", []string{"project", "delete", "acme", "--yes"}, func(s *fakeNamedProjectServer) string { return s.gotDelete }},
		{"undelete", []string{"project", "undelete", "acme"}, func(s *fakeNamedProjectServer) string { return s.gotUndelete }},
		{"update", []string{"project", "update", "acme", "--name", "acme2"}, func(s *fakeNamedProjectServer) string { return s.gotUpdate }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			fake := &fakeNamedProjectServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execProjectCommand(t, f, stdout, tc.args...)

			// Assert
			if err != nil {
				t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
			}
			if got := tc.got(fake); got != namedProjectID {
				t.Errorf("server received project id %q, want %q", got, namedProjectID)
			}
		})
	}
}

func TestProjectGet_UnknownNameIsAClearError(t *testing.T) {
	// Arrange
	fake := &fakeNamedProjectServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "get", "nope")

	// Assert
	if err == nil || !strings.Contains(err.Error(), `no Project named "nope"`) {
		t.Fatalf("err = %v, want no Project named \"nope\"", err)
	}
	if fake.gotGet != "" {
		t.Errorf("GetProject was called with %q; an unknown name must not reach it", fake.gotGet)
	}
}
