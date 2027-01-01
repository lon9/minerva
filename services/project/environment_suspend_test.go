package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

type suspendCall struct {
	projectID, environmentID, clusterID string
	suspended                           bool
}

type fakeEnvironmentSuspender struct {
	err   error
	calls []suspendCall
}

func (f *fakeEnvironmentSuspender) SetEnvironmentSuspended(_ context.Context, projectID, environmentID, clusterID string, suspended bool) error {
	f.calls = append(f.calls, suspendCall{projectID, environmentID, clusterID, suspended})
	return f.err
}

func twoEnvironments() *fakeEnvironmentService {
	return &fakeEnvironmentService{listResult: []projectrepo.Environment{
		{ID: "env-1", ProjectID: testProjectUUID, ClusterID: "cluster-a"},
		{ID: "env-2", ProjectID: testProjectUUID, ClusterID: "cluster-a"},
	}}
}

func serverWithSuspender(projects *fakeProjectService, envs *fakeEnvironmentService, s *fakeEnvironmentSuspender) *project.Server {
	return project.NewServer(projects, envs, &fakeServiceEnablementService{}, newAllowAllPermissionChecker(), project.WithEnvironmentSuspend(s))
}

func deleteRequest() *projectv1.DeleteProjectRequest {
	return withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})
}

func TestServer_DeleteProject_SuspendsEveryEnvironmentOfTheProject(t *testing.T) {
	// Arrange
	suspender := &fakeEnvironmentSuspender{}
	s := serverWithSuspender(&fakeProjectService{}, twoEnvironments(), suspender)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), deleteRequest()))

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	want := []suspendCall{
		{testProjectUUID, "env-1", "cluster-a", true},
		{testProjectUUID, "env-2", "cluster-a", true},
	}
	if len(suspender.calls) != len(want) || suspender.calls[0] != want[0] || suspender.calls[1] != want[1] {
		t.Fatalf("calls = %+v, want %+v", suspender.calls, want)
	}
}

func TestServer_DeleteProject_FailsWhenAWorkloadClusterCannotBeStopped(t *testing.T) {
	// Arrange: the deletion is requested, but stopping fails
	suspender := &fakeEnvironmentSuspender{err: errors.New("cluster unreachable")}
	s := serverWithSuspender(&fakeProjectService{}, twoEnvironments(), suspender)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), deleteRequest()))

	// Assert: the caller is told, and every Environment was still tried
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("DeleteProject = %v, want Unavailable", err)
	}
	if len(suspender.calls) != 2 {
		t.Fatalf("calls = %d, want 2 (one failure must not skip the others)", len(suspender.calls))
	}
}

func TestServer_DeleteProject_DoesNotSuspendWhenTheRequestIsRefused(t *testing.T) {
	// Arrange
	suspender := &fakeEnvironmentSuspender{}
	s := serverWithSuspender(&fakeProjectService{err: projectrepo.ErrInvalidState}, twoEnvironments(), suspender)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), deleteRequest()))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("DeleteProject = %v, want FailedPrecondition", err)
	}
	if len(suspender.calls) != 0 {
		t.Fatalf("calls = %+v, want none", suspender.calls)
	}
}

func TestServer_UndeleteProject_ResumesEveryEnvironment(t *testing.T) {
	// Arrange
	suspender := &fakeEnvironmentSuspender{}
	projects := &fakeProjectService{undeleteResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateActive}}
	s := serverWithSuspender(projects, twoEnvironments(), suspender)

	// Act
	_, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	// Assert
	if err != nil {
		t.Fatalf("UndeleteProject: %v", err)
	}
	if len(suspender.calls) != 2 || suspender.calls[0].suspended || suspender.calls[1].suspended {
		t.Fatalf("calls = %+v, want two resumes", suspender.calls)
	}
}

func TestServer_UndeleteProject_RetryAfterAFailedResumeFinishesTheResume(t *testing.T) {
	// Arrange: the Project is ACTIVE already (the first attempt restored it, then a resume failed)
	suspender := &fakeEnvironmentSuspender{}
	projects := &fakeProjectService{
		undeleteErr:      projectrepo.ErrInvalidState,
		getProjectResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateActive},
	}
	s := serverWithSuspender(projects, twoEnvironments(), suspender)

	// Act
	resp, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	// Assert
	if err != nil {
		t.Fatalf("UndeleteProject: %v", err)
	}
	if resp.GetState() != projectv1.ProjectState_PROJECT_STATE_ACTIVE {
		t.Fatalf("state = %v, want ACTIVE", resp.GetState())
	}
	if len(suspender.calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(suspender.calls))
	}
}

func TestServer_UndeleteProject_StillRefusesAProjectThatIsBeingDeleted(t *testing.T) {
	// Arrange: the cascade has started, so the Project must not come back
	suspender := &fakeEnvironmentSuspender{}
	projects := &fakeProjectService{
		undeleteErr:      projectrepo.ErrInvalidState,
		getProjectResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateDeleting},
	}
	s := serverWithSuspender(projects, twoEnvironments(), suspender)

	// Act
	_, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("UndeleteProject = %v, want FailedPrecondition", err)
	}
	if len(suspender.calls) != 0 {
		t.Fatalf("calls = %+v, want none", suspender.calls)
	}
}

func TestServer_UndeleteProject_FailsWhenAWorkloadClusterCannotBeResumed(t *testing.T) {
	// Arrange
	suspender := &fakeEnvironmentSuspender{err: errors.New("cluster unreachable")}
	projects := &fakeProjectService{undeleteResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateActive}}
	s := serverWithSuspender(projects, twoEnvironments(), suspender)

	// Act
	_, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("UndeleteProject = %v, want Unavailable", err)
	}
}
