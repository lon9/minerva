package project_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeUpdateServer struct {
	projectv1.UnimplementedProjectServiceServer

	updatedProject     *projectv1.UpdateProjectRequest
	updatedEnvironment *projectv1.UpdateEnvironmentRequest
	updateEnvErr       error
}

func (f *fakeUpdateServer) UpdateProject(_ context.Context, req *projectv1.UpdateProjectRequest) (*projectv1.Project, error) {
	f.updatedProject = req
	return &projectv1.Project{ProjectId: req.ProjectId, Name: req.GetResource().GetName()}, nil
}

func (f *fakeUpdateServer) GetProject(_ context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	return &projectv1.Project{ProjectId: req.ProjectId, Etag: "p1"}, nil
}

func (f *fakeUpdateServer) GetEnvironment(_ context.Context, req *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
	return &projectv1.Environment{EnvironmentId: req.EnvironmentId, ProjectId: req.ProjectId, Etag: "e1"}, nil
}

func (f *fakeUpdateServer) UpdateEnvironment(_ context.Context, req *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error) {
	if f.updateEnvErr != nil {
		return nil, f.updateEnvErr
	}
	f.updatedEnvironment = req
	return &projectv1.Environment{EnvironmentId: req.EnvironmentId, ProjectId: req.ProjectId, Name: req.GetResource().GetName()}, nil
}

func TestUpdate_RenamesProject(t *testing.T) {
	// Arrange
	fake := &fakeUpdateServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "update", "proj-1", "--name", "renamed")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.updatedProject == nil || fake.updatedProject.ProjectId != "proj-1" || fake.updatedProject.GetResource().GetName() != "renamed" || fake.updatedProject.GetResource().GetEtag() != "p1" {
		t.Errorf("UpdateProject got %+v, want ProjectId=proj-1 Name=renamed", fake.updatedProject)
	}
	if !strings.Contains(stdout.String(), "renamed") || !strings.Contains(stdout.String(), "proj-1") {
		t.Errorf("output = %q, want the project's new name and id", stdout.String())
	}
}

func TestUpdate_RequiresName(t *testing.T) {
	// Arrange
	fake := &fakeUpdateServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "update", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("expected an error when --name is missing")
	}
	if fake.updatedProject != nil {
		t.Errorf("UpdateProject was called with %+v, want no call", fake.updatedProject)
	}
}

func TestEnvironmentsUpdate_RenamesEnvironment(t *testing.T) {
	// Arrange
	fake := &fakeUpdateServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "update", envID, "--project", "proj-1", "--name", "qa")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.updatedEnvironment
	if got.GetResource().GetEtag() != "e1" {
		t.Errorf("etag = %q, want the one read", got.GetResource().GetEtag())
	}
	if got == nil || got.ProjectId != "proj-1" || got.EnvironmentId != envID || got.GetResource().GetName() != "qa" || strings.Join(got.GetUpdateMask().GetPaths(), ",") != "name" {
		t.Errorf("UpdateEnvironment got %+v, want ProjectId=proj-1 EnvironmentId=<envID> resource.name=qa update_mask=name", got)
	}
	if !strings.Contains(stdout.String(), "qa") || !strings.Contains(stdout.String(), envID) {
		t.Errorf("output = %q, want the environment's new name and id", stdout.String())
	}
}

func TestEnvironmentsUpdate_ReportsServerError(t *testing.T) {
	// Arrange
	fake := &fakeUpdateServer{updateEnvErr: status.Error(codes.AlreadyExists, "name taken")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "update", envID, "--project", "proj-1", "--name", "production")

	// Assert
	if err == nil {
		t.Fatal("expected the server's AlreadyExists to surface as an error")
	}
}
