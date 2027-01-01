package project_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

func newProjectServerWith(projects *fakeProjectService, authz *fakePermissionChecker, opts ...project.ServerOption) *project.Server {
	return project.NewServer(projects, &fakeEnvironmentService{}, &fakeServiceEnablementService{}, authz, opts...)
}

func undeleteRequest() *projectv1.UndeleteProjectRequest {
	return withCallerHeaders(&projectv1.UndeleteProjectRequest{ProjectId: testProjectUUID})
}

func TestServer_UndeleteProject_ReturnsTheRestoredActiveProject(t *testing.T) {
	// Arrange
	projects := &fakeProjectService{undeleteResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateActive}}
	s := newProjectServerWith(projects, newAllowAllPermissionChecker())

	// Act
	resp, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	// Assert
	if err != nil {
		t.Fatalf("UndeleteProject: %v", err)
	}
	if resp.GetProjectId() != testProjectUUID || resp.GetState() != projectv1.ProjectState_PROJECT_STATE_ACTIVE {
		t.Fatalf("response = %v, want the ACTIVE project %s", resp, testProjectUUID)
	}
	if projects.gotUndeleteID != testProjectUUID {
		t.Fatalf("service called with %q", projects.gotUndeleteID)
	}
}

func TestServer_UndeleteProject_RequiresTheProjectDeletePermission(t *testing.T) {
	projects := &fakeProjectService{}
	s := newProjectServerWith(projects, newDenyAllPermissionChecker())

	_, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("UndeleteProject = %v, want PermissionDenied", err)
	}
	if projects.gotUndeleteID != "" {
		t.Fatal("service was called despite the permission denial")
	}
}

func TestServer_UndeleteProject_MapsAnInvalidStateToFailedPrecondition(t *testing.T) {
	s := newProjectServerWith(&fakeProjectService{undeleteErr: projectrepo.ErrInvalidState}, newAllowAllPermissionChecker())

	_, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("UndeleteProject = %v, want FailedPrecondition", err)
	}
}

func TestServer_UndeleteProject_MapsMissingProjectToNotFound(t *testing.T) {
	s := newProjectServerWith(&fakeProjectService{undeleteErr: projectrepo.ErrNotFound}, newAllowAllPermissionChecker())

	_, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest()))

	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("UndeleteProject = %v, want NotFound", err)
	}
}

func TestServer_DeleteProject_MapsAnInvalidStateToFailedPrecondition(t *testing.T) {
	// A project already DELETING/DELETED cannot be scheduled for deletion again.
	s := newProjectServerWith(&fakeProjectService{err: projectrepo.ErrInvalidState}, newAllowAllPermissionChecker())

	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("DeleteProject = %v, want FailedPrecondition", err)
	}
}

func TestServer_GetProject_ExposesTheLifecycleStateAndDeleteRequestedAt(t *testing.T) {
	// Arrange
	requestedAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateDeleteRequested, DeleteRequestedAt: &requestedAt}}
	s := newProjectServerWith(projects, newAllowAllPermissionChecker())

	// Act
	resp, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: testProjectUUID})))

	// Assert
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if resp.GetState() != projectv1.ProjectState_PROJECT_STATE_DELETE_REQUESTED {
		t.Errorf("state = %v, want DELETE_REQUESTED", resp.GetState())
	}
	if got := resp.GetDeleteRequestTime().AsTime(); !got.Equal(requestedAt) {
		t.Errorf("delete_requested_at = %v, want %v", got, requestedAt)
	}
}

func TestServer_UndeleteProject_PublishesProjectUndeletedEventAndAuditsTheRestore(t *testing.T) {
	// Arrange
	notifications := &fakeNotificationRecorder{}
	audits := &fakeAuditRecorder{}
	s := newProjectServerWith(&fakeProjectService{undeleteResult: projectrepo.Project{ID: testProjectUUID}}, newAllowAllPermissionChecker(),
		project.WithNotificationRecorder(notifications), project.WithAuditRecorder(audits))

	// Act
	if _, err := s.UndeleteProject(connecttest.WithRequest(t, context.Background(), undeleteRequest())); err != nil {
		t.Fatalf("UndeleteProject: %v", err)
	}

	// Assert
	wantEvent := platformevents.Event{EventType: "project.undeleted", Scope: platformevents.ScopeProject, Severity: platformevents.SeverityInfo, ProjectID: testProjectUUID}
	if got := requireOneNotificationEvent(t, notifications); got != wantEvent {
		t.Errorf("notification = %+v, want %+v", got, wantEvent)
	}
	wantAudit := auditlog.Event{ProjectID: testProjectUUID, ActorType: auditlog.ActorUser, ActorID: "user-1", Action: "project.projects.undelete", ResourceType: "project", ResourceID: testProjectUUID, Outcome: auditlog.OutcomeSuccess}
	if got := requireOneAuditEvent(t, audits); got != wantAudit {
		t.Errorf("audit = %+v, want %+v", got, wantAudit)
	}
}

func TestServer_DeleteProject_MapsTheInternalProjectRefusalToFailedPrecondition(t *testing.T) {
	s := newProjectServerWith(&fakeProjectService{err: project.ErrInternalProject}, newAllowAllPermissionChecker())

	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})))

	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("DeleteProject = %v, want FailedPrecondition", err)
	}
}

func TestServer_GetProject_ExposesTheGracePeriodExpiry(t *testing.T) {
	// Arrange
	requestedAt := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateDeleteRequested, DeleteRequestedAt: &requestedAt}}
	s := newProjectServerWith(projects, newAllowAllPermissionChecker())

	// Act
	resp, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: testProjectUUID})))

	// Assert
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	want := requestedAt.Add(project.DeletionGracePeriod)
	if got := resp.GetGracePeriodExpireTime().AsTime(); !got.Equal(want) {
		t.Fatalf("grace_period_expires_at = %v, want %v", got, want)
	}
}

func TestServer_GetProject_OmitsTheGracePeriodExpiryForAnActiveProject(t *testing.T) {
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: testProjectUUID, State: projectrepo.StateActive}}
	s := newProjectServerWith(projects, newAllowAllPermissionChecker())

	resp, err := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: testProjectUUID})))

	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if resp.GetGracePeriodExpireTime() != nil {
		t.Fatalf("grace_period_expires_at = %v, want nil", resp.GetGracePeriodExpireTime())
	}
}
