package project_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

type fakeAuditRecorder = auditlogtest.Recorder

// testProjectUUID has the shape of a real projects.id (a UUID). DeleteProject
// only audits IDs of that shape.
const testProjectUUID = "3f2b8c1e-9d4a-4f6b-8a1c-2e5d7b9c0a11"

func newAuditedProjectServer(projects *fakeProjectService, authz *fakePermissionChecker, rec auditlog.Recorder) *project.Server {
	return project.NewServer(projects, &fakeEnvironmentService{}, &fakeServiceEnablementService{}, authz,
		project.WithAuditRecorder(rec))
}

func requireOneAuditEvent(t *testing.T, rec *fakeAuditRecorder) auditlog.Event {
	t.Helper()
	if len(rec.Events) != 1 {
		t.Fatalf("recorded %d audit events (%+v), want exactly 1", len(rec.Events), rec.Events)
	}
	return rec.Events[0]
}

func TestServer_CreateProject_RecordsSuccessEventScopedToTheNewProject(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app", CreatedBy: "user-1"}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	want := auditlog.Event{
		ProjectID:    "proj-1",
		ActorType:    auditlog.ActorUser,
		ActorID:      "user-1",
		Action:       "project.projects.create",
		ResourceType: "project",
		ResourceID:   "proj-1",
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     `{"name":"my-app"}`,
	}
	if got != want {
		t.Errorf("event = %+v, want %+v", got, want)
	}
}

func TestServer_CreateProject_BoundsTheNameInMetadata(t *testing.T) {
	// Arrange: Project names have no length limit, and the writer refuses an
	// event whose metadata exceeds 16 KiB. Unbounded, a caller could create a
	// project whose create event is never stored.
	rec := &fakeAuditRecorder{}
	name := strings.Repeat("あ", 5000) // 15000 bytes; the cut must not split a rune
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: testProjectUUID, Name: name}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: name})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	if len(got.Metadata) > 1024 {
		t.Fatalf("metadata is %d bytes, want it bounded well under the writer's 16 KiB limit", len(got.Metadata))
	}
	var meta struct{ Name string }
	if err := json.Unmarshal([]byte(got.Metadata), &meta); err != nil {
		t.Fatalf("metadata %q is not valid JSON: %v", got.Metadata, err)
	}
	if !utf8.ValidString(meta.Name) || meta.Name == "" || !strings.HasPrefix(name, meta.Name) {
		t.Errorf("metadata name = %q, want a non-empty valid-UTF-8 prefix of the project name", meta.Name)
	}
}

func TestServer_CreateProject_EscapesTheProjectNameInMetadata(t *testing.T) {
	// Arrange: the name is caller-controlled, so it must not be able to break
	// out of the JSON metadata string.
	rec := &fakeAuditRecorder{}
	name := `evil","actor":"root`
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: name}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: name})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if got := requireOneAuditEvent(t, rec).Metadata; got != `{"name":"evil\",\"actor\":\"root"}` {
		t.Errorf("Metadata = %s, want the name escaped inside one JSON string", got)
	}
}

func TestServer_CreateProject_RecordsServiceAccountCallerAsServiceAccount(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)
	req := &projectv1.CreateProjectRequest{Name: "my-app"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "sa-9")

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	if got.ActorType != auditlog.ActorServiceAccount || got.ActorID != "sa-9" {
		t.Errorf("actor = %s/%s, want service_account/sa-9", got.ActorType, got.ActorID)
	}
}

func TestServer_CreateProject_RecordsAPlatformOperatorCallerAsOperator(t *testing.T) {
	// Arrange: a Platform Operator acting through a tenant RoleBinding is shown to
	// the tenant as an operator, not as one of their own users (design 3.4節).
	rec := &fakeAuditRecorder{}
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)
	req := &projectv1.CreateProjectRequest{Name: "my-app"}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	if got.ActorType != auditlog.ActorOperator || got.ActorID != "op-1" {
		t.Errorf("actor = %s/%s, want operator/op-1", got.ActorType, got.ActorID)
	}
}

func TestServer_CreateProject_RecordsNothingWhenNoProjectWasCreated(t *testing.T) {
	// Arrange: a failed create has no project to scope the event to (the writer
	// rejects an event with no project_id), so nothing is recorded.
	rec := &fakeAuditRecorder{}
	s := newAuditedProjectServer(&fakeProjectService{err: errors.New("db down")}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})))

	// Assert
	if err == nil {
		t.Fatal("CreateProject succeeded, want the service error")
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events", rec.Events)
	}
}

func TestServer_DeleteProject_RecordsOutcomePerResult(t *testing.T) {
	tests := []struct {
		name        string
		projects    *fakeProjectService
		authz       *fakePermissionChecker
		wantOutcome auditlog.Outcome
		wantCode    connect.Code // 0: the RPC succeeds
		wantDeleted bool
	}{
		{name: "success", projects: &fakeProjectService{}, authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeSuccess, wantDeleted: true},
		{name: "permission denied", projects: &fakeProjectService{}, authz: newDenyAllPermissionChecker(), wantOutcome: auditlog.OutcomeDenied, wantCode: connect.CodePermissionDenied},
		// The RPC still fails closed, but an outage of the permission check is not
		// evidence that the caller was refused, so it is not audited as a denial.
		{name: "authz unreachable is an error, not a denial", projects: &fakeProjectService{}, authz: &fakePermissionChecker{Err: errors.New("authz down")}, wantOutcome: auditlog.OutcomeError, wantCode: connect.CodePermissionDenied},
		{name: "service failure", projects: &fakeProjectService{err: errors.New("db down")}, authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeError, wantCode: connect.CodeInternal, wantDeleted: true},
		{name: "not found", projects: &fakeProjectService{err: projectrepo.ErrNotFound}, authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeError, wantCode: connect.CodeNotFound, wantDeleted: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedProjectServer(tt.projects, tt.authz, rec)

			// Act
			_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})))

			// Assert: the RPC's own result is what it was before auditing existed.
			if tt.wantCode == 0 && err != nil {
				t.Fatalf("DeleteProject: %v", err)
			}
			if tt.wantCode != 0 && connect.CodeOf(err) != tt.wantCode {
				t.Fatalf("DeleteProject err = %v, want code %v", err, tt.wantCode)
			}
			got := requireOneAuditEvent(t, rec)
			want := auditlog.Event{
				ProjectID:    testProjectUUID,
				ActorType:    auditlog.ActorUser,
				ActorID:      "user-1",
				Action:       "project.projects.delete",
				ResourceType: "project",
				ResourceID:   testProjectUUID,
				Outcome:      tt.wantOutcome,
			}
			if got != want {
				t.Errorf("event = %+v, want %+v", got, want)
			}
			if deleted := tt.projects.gotDeleteID != ""; deleted != tt.wantDeleted {
				t.Errorf("service DeleteProject called = %v, want %v", deleted, tt.wantDeleted)
			}
		})
	}
}

func TestServer_DeleteProject_RecordsNothingForAnIDThatCannotBeAProject(t *testing.T) {
	// Arrange: an unauthorized caller controls this string. Recording it would let
	// any principal write events under arbitrary project_ids (junk scopes in the
	// store, retention cache and queue), so only the shape of a real projects.id
	// is recorded. The RPC itself is unaffected.
	for name, id := range map[string]string{
		"empty":      "",
		"not a uuid": "internal-project",
		"oversized":  strings.Repeat("a", 300),
	} {
		t.Run(name, func(t *testing.T) {
			rec := &fakeAuditRecorder{}
			s := newAuditedProjectServer(&fakeProjectService{}, newDenyAllPermissionChecker(), rec)

			// Act
			_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: id})))

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("err = %v, want PermissionDenied", err)
			}
			if len(rec.Events) != 0 {
				t.Errorf("recorded %+v, want no events", rec.Events)
			}
		})
	}
}

func TestServer_DeleteProject_RecordsTheProjectIDInItsCanonicalLowercaseForm(t *testing.T) {
	// Arrange: ValidProjectID accepts either case and Postgres normalizes a uuid to
	// lowercase, so an event kept under the caller's casing would sit in a scope
	// the tenant's own (lowercase) queries never read.
	rec := &fakeAuditRecorder{}
	s := newAuditedProjectServer(&fakeProjectService{}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: strings.ToUpper(testProjectUUID)})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	got := requireOneAuditEvent(t, rec)
	if got.ProjectID != testProjectUUID || got.ResourceID != testProjectUUID {
		t.Errorf("ProjectID/ResourceID = %q/%q, want both %q", got.ProjectID, got.ResourceID, testProjectUUID)
	}
}

func TestServer_DeleteProject_RecordsNothingForAnUnauthenticatedCaller(t *testing.T) {
	// Arrange: no ForwardAuth headers, so there is no actor to attribute.
	rec := &fakeAuditRecorder{}
	s := newAuditedProjectServer(&fakeProjectService{}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), &projectv1.DeleteProjectRequest{ProjectId: "proj-1"}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want CodeUnauthenticated", err)
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events", rec.Events)
	}
}

func TestServer_ReadOperations_AreNotAudited(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	projects := &fakeProjectService{getProjectResult: projectrepo.Project{ID: "proj-1"}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)

	// Act
	_, getErr := s.GetProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.GetProjectRequest{ProjectId: "proj-1"})))
	_, listErr := s.ListProjects(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.ListProjectsRequest{})))

	// Assert
	if getErr != nil || listErr != nil {
		t.Fatalf("GetProject err = %v, ListProjects err = %v", getErr, listErr)
	}
	if len(rec.Events) != 0 {
		t.Errorf("recorded %+v, want no events for reads", rec.Events)
	}
}

func TestNewServer_WithoutAuditRecorderStillServes(t *testing.T) {
	// Arrange: no option, as in every existing caller and test.
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	s := newProjectTestServer(projects)

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateProject without a recorder: %v", err)
	}
}

func TestServer_CreateProject_RecordsTheClientTheCallersTokenWasIssuedTo(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	projects := &fakeProjectService{createResult: projectrepo.Project{ID: "proj-1", Name: "my-app"}}
	s := newAuditedProjectServer(projects, newAllowAllPermissionChecker(), rec)
	req := withCallerHeaders(&projectv1.CreateProjectRequest{Name: "my-app"})
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalClientID, "mcp-client")

	// Act
	_, err := s.CreateProject(connecttest.WithRequest(t, context.Background(), req))

	// Assert: next to the metadata the create already records
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if got := requireOneAuditEvent(t, rec).Metadata; got != `{"client_id":"mcp-client","name":"my-app"}` {
		t.Errorf("metadata = %s, want the name and the client_id", got)
	}
}

func TestServer_DeleteProject_RecordsTheClientOfARefusedCallerToo(t *testing.T) {
	// Arrange
	rec := &fakeAuditRecorder{}
	s := newAuditedProjectServer(&fakeProjectService{}, newDenyAllPermissionChecker(), rec)
	req := withCallerHeaders(&projectv1.DeleteProjectRequest{ProjectId: testProjectUUID})
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalClientID, "mcp-client")

	// Act
	_, err := s.DeleteProject(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("DeleteProject err = %v, want PermissionDenied", err)
	}
	got := requireOneAuditEvent(t, rec)
	if got.Outcome != auditlog.OutcomeDenied || got.Metadata != `{"client_id":"mcp-client"}` {
		t.Errorf("event = %+v, want a denied event whose metadata is the client_id", got)
	}
}

func TestServer_UpdateProject_RecordsOutcomePerResult(t *testing.T) {
	tests := []struct {
		name        string
		projects    *fakeProjectService
		authz       *fakePermissionChecker
		wantOutcome auditlog.Outcome
		wantCode    connect.Code // 0: the RPC succeeds
	}{
		{name: "success", projects: &fakeProjectService{}, authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeSuccess},
		{name: "permission denied", projects: &fakeProjectService{}, authz: newDenyAllPermissionChecker(), wantOutcome: auditlog.OutcomeDenied, wantCode: connect.CodePermissionDenied},
		{name: "not found", projects: &fakeProjectService{updateErr: projectrepo.ErrNotFound}, authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeError, wantCode: connect.CodeNotFound},
		{name: "project pending deletion", projects: &fakeProjectService{updateErr: projectrepo.ErrInvalidState}, authz: newAllowAllPermissionChecker(), wantOutcome: auditlog.OutcomeError, wantCode: connect.CodeFailedPrecondition},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			rec := &fakeAuditRecorder{}
			s := newAuditedProjectServer(tt.projects, tt.authz, rec)

			// Act
			_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: testProjectUUID, Resource: &projectv1.Project{Name: "renamed"}, UpdateMask: nameOnlyMask})))

			// Assert
			if tt.wantCode == 0 && err != nil {
				t.Fatalf("UpdateProject: %v", err)
			}
			if tt.wantCode != 0 && connect.CodeOf(err) != tt.wantCode {
				t.Fatalf("UpdateProject err = %v, want code %v", err, tt.wantCode)
			}
			got := requireOneAuditEvent(t, rec)
			want := auditlog.Event{
				ProjectID:    testProjectUUID,
				ActorType:    auditlog.ActorUser,
				ActorID:      "user-1",
				Action:       "project.projects.update",
				ResourceType: "project",
				ResourceID:   testProjectUUID,
				Outcome:      tt.wantOutcome,
				Metadata:     `{"name":"renamed"}`,
			}
			if got != want {
				t.Errorf("event = %+v, want %+v", got, want)
			}
		})
	}
}

func TestServer_UpdateProject_RecordsNothingForAnInvalidRequest(t *testing.T) {
	// Arrange: a blank name is rejected before the operation, like an ID that
	// cannot be a project - neither is an attempt on a real Project.
	rec := &fakeAuditRecorder{}
	s := newAuditedProjectServer(&fakeProjectService{}, newAllowAllPermissionChecker(), rec)

	// Act
	_, err := s.UpdateProject(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.UpdateProjectRequest{ProjectId: testProjectUUID, Resource: &projectv1.Project{Name: " "}, UpdateMask: nameOnlyMask})))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want CodeInvalidArgument", err)
	}
	if len(rec.Events) != 0 {
		t.Fatalf("recorded %+v, want nothing", rec.Events)
	}
}
