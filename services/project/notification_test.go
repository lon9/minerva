package project_test

import (
	"context"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/platformevents/platformeventstest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/platformevents"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

type fakeNotificationRecorder = platformeventstest.Recorder

func newNotifiedProjectServer(projects *fakeProjectService, authz *fakePermissionChecker, rec platformevents.Recorder) *project.Server {
	return project.NewServer(projects, &fakeEnvironmentService{}, &fakeServiceEnablementService{}, authz,
		project.WithNotificationRecorder(rec))
}

func requireOneNotificationEvent(t *testing.T, rec *fakeNotificationRecorder) platformevents.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("published %d notification events (%+v), want exactly 1", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

func TestServer_CreateProject_PublishesProjectCreatedEventScopedToTheNewProject(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app", CreatedBy: "user-1"}}
	s := newNotifiedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	want := platformevents.Event{
		EventType: "project.created",
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityInfo,
		ProjectID: "proj-1",
		Payload:   `{"name":"my-app"}`,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_CreateProject_BoundsTheNameInTheNotificationPayload(t *testing.T) {
	// Arrange: an unbounded name could push the event over platformevents'
	// per-event size limit, which the client silently drops rather than
	// resend - so the create event would never reach notification-worker.
	rec := &fakeNotificationRecorder{}
	name := strings.Repeat("あ", 5000) // 15000 bytes; the cut must not split a rune
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: name}}
	s := newNotifiedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: name})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	if len(got.Payload) > 1024 {
		t.Fatalf("payload is %d bytes, want it bounded well under platformevents' 32 KiB per-event limit", len(got.Payload))
	}
}

func TestServer_CreateProject_PublishesNothingWhenNoProjectWasCreated(t *testing.T) {
	// Arrange: a failed create has no project to scope the event to.
	rec := &fakeNotificationRecorder{}
	s := newNotifiedProjectServer(&fakeProjectService{err: connect.NewError(connect.CodeInternal, "")}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})))

	// Assert
	if err == nil {
		t.Fatal("CreateProject succeeded, want the service error")
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events", rec.Events)
	}
}

func TestServer_DeleteProject_PublishesProjectDeleteRequestedEventOnSuccess(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedProjectServer(&fakeProjectService{}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	got := requireOneNotificationEvent(t, rec)
	want := platformevents.Event{
		EventType: "project.delete_requested",
		Scope:     platformevents.ScopeProject,
		Severity:  platformevents.SeverityWarning,
		ProjectID: testProjectUUID,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_DeleteProject_PublishesNothingWhenPermissionIsDenied(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedProjectServer(&fakeProjectService{}, newDenyAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("DeleteProject err = %v, want PermissionDenied", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for a denied delete", rec.Events)
	}
}

func TestServer_DeleteProject_PublishesNothingWhenDeleteFails(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	s := newNotifiedProjectServer(&fakeProjectService{err: projectrepo.ErrNotFound}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})))

	// Assert
	if err == nil {
		t.Fatal("DeleteProject succeeded, want the service error")
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for a failed delete", rec.Events)
	}
}

func TestServer_ReadOperations_PublishNoNotifications(t *testing.T) {
	// Arrange
	rec := &fakeNotificationRecorder{}
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1"}}
	s := newNotifiedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, getErr := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "proj-1"})))
	_, listErr := s.ListProjects(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListProjectsRequest{})))

	// Assert
	if getErr != nil || listErr != nil {
		t.Fatalf("GetProject err = %v, ListProjects err = %v", getErr, listErr)
	}
	if len(rec.Events) != 0 {
		t.Errorf("published %+v, want no events for reads", rec.Events)
	}
}

func TestNewServer_WithoutNotificationRecorderStillServes(t *testing.T) {
	// Arrange: no option, as in every existing caller and test.
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject without a notification recorder: %v", err)
	}
}
