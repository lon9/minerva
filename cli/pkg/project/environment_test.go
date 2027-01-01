package project_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeEnvironmentServer struct {
	deletedProjectID string
	projectv1.UnimplementedProjectServiceServer

	created      *projectv1.Environment
	gotProjectID string
	deletedID    string
	createErr    error
	deleteErr    error
}

func (f *fakeEnvironmentServer) CreateEnvironment(ctx context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = &projectv1.Environment{EnvironmentId: "env-1", ProjectId: req.ProjectId, Name: req.Name}
	return f.created, nil
}

func (f *fakeEnvironmentServer) ListEnvironments(ctx context.Context, req *projectv1.ListEnvironmentsRequest) (*projectv1.ListEnvironmentsResponse, error) {
	f.gotProjectID = req.ProjectId
	return &projectv1.ListEnvironmentsResponse{Environments: []*projectv1.Environment{{EnvironmentId: "env-1", ProjectId: req.ProjectId, Name: "staging", Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "IsolationMissing", Message: "no policy"}}}}, nil
}

func (f *fakeEnvironmentServer) DeleteEnvironment(ctx context.Context, req *projectv1.DeleteEnvironmentRequest) (*projectv1.DeleteEnvironmentResponse, error) {
	f.deletedProjectID = req.GetProjectId()
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	f.deletedID = req.EnvironmentId
	return &projectv1.DeleteEnvironmentResponse{}, nil
}

func TestEnvironmentsCreate_CreatesEnvironment(t *testing.T) {
	// Arrange
	fake := &fakeEnvironmentServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "create", "--project", testProjectID, "--name", "staging")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v\noutput:\n%s", err, stdout.String())
	}
	if fake.created == nil || fake.created.ProjectId != testProjectID || fake.created.Name != "staging" {
		t.Errorf("CreateEnvironment got %+v, want ProjectId=proj-1 Name=staging", fake.created)
	}
	if !strings.Contains(stdout.String(), "env-1") {
		t.Errorf("output = %q, want the new environment's id", stdout.String())
	}
}

func TestEnvironmentsList_RendersResults(t *testing.T) {
	// Arrange
	fake := &fakeEnvironmentServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "list", "--project", testProjectID)

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.gotProjectID != testProjectID {
		t.Errorf("ListEnvironments saw project_id = %q, want proj-1", fake.gotProjectID)
	}
	if !strings.Contains(stdout.String(), "staging") {
		t.Errorf("output = %q, want the environment listed", stdout.String())
	}
	if !strings.Contains(stdout.String(), "IsolationMissing") {
		t.Errorf("output = %q, want the failure reason so a user can tell why it is not usable", stdout.String())
	}
}

func TestEnvironmentsDelete_DeletesNonInteractively(t *testing.T) {
	// Arrange
	fake := &fakeEnvironmentServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "delete", envID, "--project", testProjectID, "--yes")

	// Assert
	if err != nil {
		t.Fatalf("execProjectCommand: %v", err)
	}
	if fake.deletedProjectID != testProjectID {
		t.Errorf("DeleteEnvironment project_id = %q, want %q", fake.deletedProjectID, testProjectID)
	}
	if fake.deletedID != envID {
		t.Errorf("DeleteEnvironment id = %q, want envID", fake.deletedID)
	}
}

func TestEnvironmentsCreate_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeEnvironmentServer{createErr: status.Error(codes.PermissionDenied, "no project.environments.create")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "create", "--project", testProjectID, "--name", "staging")

	// Assert
	if err == nil {
		t.Fatal("execProjectCommand(environments create, permission denied): want error, got nil")
	}
}

func TestEnvironmentsDelete_PropagatesError(t *testing.T) {
	// Arrange
	fake := &fakeEnvironmentServer{deleteErr: status.Error(codes.NotFound, "no such environment")}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "delete", envID, "--project", testProjectID, "--yes")

	// Assert
	if err == nil {
		t.Fatal("execProjectCommand(environments delete, not found): want error, got nil")
	}
}

func TestEnvironmentsDelete_ByNameResolvesWithinTheProject(t *testing.T) {
	// Arrange (the fake lists the Environment named "staging" as env-1)
	fake := &fakeEnvironmentServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "delete", "staging", "--project", testProjectID, "--yes")

	// Assert
	if err != nil || fake.deletedID != "env-1" {
		t.Errorf("err=%v deletedID=%q, want env-1", err, fake.deletedID)
	}
}

func TestEnvironmentsDelete_ByNameWithoutProjectFailsBeforeTheCall(t *testing.T) {
	// Arrange
	fake := &fakeEnvironmentServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "delete", "staging", "--yes")

	// Assert
	if err == nil || fake.deletedID != "" {
		t.Errorf("err=%v deletedID=%q, want an error and no delete", err, fake.deletedID)
	}
}

func TestEnvironmentsDelete_AcceptsTheProjectByName(t *testing.T) {
	// Arrange (the fake names its Project "acme" with the id proj-1)
	fake := &fakeEnvironmentServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execProjectCommand(t, f, stdout, "project", "environments", "delete", "staging", "--project", "acme", "--yes")

	// Assert
	if err != nil || fake.gotProjectID != testProjectID || fake.deletedID != "env-1" {
		t.Errorf("err=%v listedProject=%q deletedID=%q, want proj-1 and env-1", err, fake.gotProjectID, fake.deletedID)
	}
}

func (f *fakeEnvironmentServer) ListProjects(context.Context, *projectv1.ListProjectsRequest) (*projectv1.ListProjectsResponse, error) {
	return &projectv1.ListProjectsResponse{Projects: []*projectv1.Project{{ProjectId: testProjectID, Name: "acme"}}}, nil
}

// testProjectID is a UUID: --project resolves anything else as a name.
const testProjectID = "11111111-1111-4111-8111-111111111111"
