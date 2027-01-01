package project_test

import (
	"context"
	"strings"
	"testing"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeLookupServer struct {
	projectv1.UnimplementedProjectServiceServer

	undeleted *projectv1.UndeleteProjectRequest
	gotEnv    *projectv1.GetEnvironmentRequest
	available *projectv1.ListAvailableServicesRequest
}

func (f *fakeLookupServer) UndeleteProject(_ context.Context, req *projectv1.UndeleteProjectRequest) (*projectv1.Project, error) {
	f.undeleted = req
	return &projectv1.Project{ProjectId: req.ProjectId, Name: "acme"}, nil
}

func (f *fakeLookupServer) GetEnvironment(_ context.Context, req *projectv1.GetEnvironmentRequest) (*projectv1.Environment, error) {
	f.gotEnv = req
	return &projectv1.Environment{EnvironmentId: req.EnvironmentId, ProjectId: req.ProjectId, Name: "staging"}, nil
}

func (f *fakeLookupServer) ListAvailableServices(_ context.Context, req *projectv1.ListAvailableServicesRequest) (*projectv1.ListAvailableServicesResponse, error) {
	f.available = req
	return &projectv1.ListAvailableServicesResponse{Services: []*projectv1.AvailableService{
		{ServiceName: "release", Description: "Releases", RequiredServices: []string{"application", "build"}},
	}}, nil
}

func TestUndelete_RestoresProject(t *testing.T) {
	// Arrange
	fake := &fakeLookupServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "undelete", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.undeleted == nil || fake.undeleted.ProjectId != "proj-1" {
		t.Errorf("UndeleteProject got %+v, want ProjectId=proj-1", fake.undeleted)
	}
	if !strings.Contains(stdout.String(), "proj-1") {
		t.Errorf("output = %q, want the project id", stdout.String())
	}
}

func TestEnvironmentsGet_PrintsEnvironment(t *testing.T) {
	// Arrange
	fake := &fakeLookupServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "get", envID, "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.gotEnv == nil || fake.gotEnv.ProjectId != "proj-1" || fake.gotEnv.EnvironmentId != envID {
		t.Errorf("GetEnvironment got %+v", fake.gotEnv)
	}
	if !strings.Contains(stdout.String(), "staging") {
		t.Errorf("output = %q, want the environment name", stdout.String())
	}
}

func TestServicesAvailable_ListsServicesWithDependencies(t *testing.T) {
	// Arrange
	fake := &fakeLookupServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "services", "available", "--project", "proj-1")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.available == nil || fake.available.ProjectId != "proj-1" {
		t.Errorf("ListAvailableServices got %+v", fake.available)
	}
	out := stdout.String()
	if !strings.Contains(out, "release") || !strings.Contains(out, "application,build") {
		t.Errorf("output = %q, want the service and its required services", out)
	}
}
