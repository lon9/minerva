package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/project"
)

func updateEnvironmentRequest(projectID, environmentID, name string) *projectv1.UpdateEnvironmentRequest {
	return updateEnvironmentRequestWith(projectID, environmentID, &projectv1.Environment{Name: name}, "name")
}

func updateEnvironmentRequestWith(projectID, environmentID string, resource *projectv1.Environment, paths ...string) *projectv1.UpdateEnvironmentRequest {
	// The fake's Environment has a zero UpdatedAt, so this is the etag a caller
	// that just read it would send.
	if resource.Etag == "" {
		resource.Etag = etag.FromTime(time.Time{})
	}
	return withCallerHeaders(&projectv1.UpdateEnvironmentRequest{
		ProjectId: projectID, EnvironmentId: environmentID, Resource: resource, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	})
}

func TestServer_UpdateEnvironment_RenamesAndTranslatesResponse(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{
		getResult:    projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging"},
		updateResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "qa", ClusterID: "cluster-1"},
	}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", "qa")))

	// Assert
	if err != nil {
		t.Fatalf("UpdateEnvironment: %v", err)
	}
	if environments.gotUpdateID != "env-1" || environments.gotUpdateName != "qa" {
		t.Fatalf("service called with id=%q name=%q, want env-1/qa", environments.gotUpdateID, environments.gotUpdateName)
	}
	if resp.GetEnvironmentId() != "env-1" || resp.GetProjectId() != "proj-1" || resp.GetName() != "qa" || resp.GetClusterId() != "cluster-1" {
		t.Fatalf("resp = %+v, want id=env-1 project_id=proj-1 name=qa cluster_id=cluster-1", resp)
	}
}

func TestServer_UpdateEnvironment_ChecksUpdatePermissionAgainstRequestedProject(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, authz)

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", "qa")))

	// Assert
	if err != nil {
		t.Fatalf("UpdateEnvironment: %v", err)
	}
	if authz.Calls != 1 || authz.GotProjectID != "proj-1" || authz.GotPermissionKey != project.PermissionEnvironmentUpdate {
		t.Fatalf("CheckPermission called %d times with project=%q key=%q, want 1 call with proj-1/%s", authz.Calls, authz.GotProjectID, authz.GotPermissionKey, project.PermissionEnvironmentUpdate)
	}
}

func TestServer_UpdateEnvironment_DeniedCallerLearnsNothingAboutTheEnvironment(t *testing.T) {
	// Arrange
	environments := &fakeEnvironmentService{}
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, environments, newDenyAllPermissionChecker())

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", "qa")))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want CodePermissionDenied", err)
	}
	if environments.gotGetID != "" || environments.updateCalls != 0 {
		t.Fatalf("environment looked up (%q) or updated (%d times) before authorization", environments.gotGetID, environments.updateCalls)
	}
}

func TestServer_UpdateEnvironment_ReportsNotFoundForAnEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange: the caller may update environments in proj-1, but env-1 belongs
	// to proj-2. Updating it would be a confused-deputy rename.
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-2", Name: "staging"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", "qa")))

	// Assert
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("err = %v, want CodeNotFound", err)
	}
	if environments.updateCalls != 0 {
		t.Fatalf("service UpdateEnvironment called %d times, want 0", environments.updateCalls)
	}
}

func TestServer_UpdateEnvironment_RejectsEmptyOrBlankName(t *testing.T) {
	for _, name := range []string{"", "   "} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
			s := newFullProjectTestServer(&fakeProjectService{}, environments)

			// Act
			_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", name)))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want CodeInvalidArgument", err)
			}
			if environments.updateCalls != 0 {
				t.Fatalf("service UpdateEnvironment called %d times, want 0", environments.updateCalls)
			}
		})
	}
}

func TestServer_UpdateEnvironment_MapsServiceErrors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode connect.Code
	}{
		{name: "unknown environment", err: projectrepo.ErrNotFound, wantCode: connect.CodeNotFound},
		{name: "name already used in the project", err: projectrepo.ErrNameTaken, wantCode: connect.CodeAlreadyExists},
		{name: "changed since it was read", err: etag.ErrMismatch, wantCode: connect.CodeAborted},
		{name: "unexpected failure", err: errors.New("db down"), wantCode: connect.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			environments := &fakeEnvironmentService{
				getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"},
				updateErr: tt.err,
			}
			s := newFullProjectTestServer(&fakeProjectService{}, environments)

			// Act
			_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", "qa")))

			// Assert
			if connect.CodeOf(err) != tt.wantCode {
				t.Fatalf("err = %v, want code %v", err, tt.wantCode)
			}
		})
	}
}

func TestServer_UpdateEnvironment_ChecksPermissionBeforeValidatingTheName(t *testing.T) {
	// Arrange: an unauthorised caller must not learn anything from validation.
	s := newFullProjectTestServerWithAuthz(&fakeProjectService{}, &fakeEnvironmentService{}, newDenyAllPermissionChecker())

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", " ")))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want CodePermissionDenied (not InvalidArgument)", err)
	}
}

func TestServer_UpdateEnvironment_PassesTheReadUpdatedAtToTheService(t *testing.T) {
	// Arrange
	updatedAt := time.Date(2026, 11, 1, 10, 0, 0, 123456000, time.UTC)
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging", UpdatedAt: updatedAt}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Name: "qa", Etag: etag.FromTime(updatedAt)}, "name")))

	// Assert
	if err != nil {
		t.Fatalf("UpdateEnvironment: %v", err)
	}
	if !environments.gotUpdateIfUpdatedAt.Equal(updatedAt) {
		t.Fatalf("service called with ifUpdatedAt %v, want %v", environments.gotUpdateIfUpdatedAt, updatedAt)
	}
}

func TestServer_UpdateEnvironment_RefusesAStaleEtagWithoutWriting(t *testing.T) {
	// Arrange
	updatedAt := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging", UpdatedAt: updatedAt}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Name: "qa", Etag: "1"}, "name")))

	// Assert
	if connect.CodeOf(err) != connect.CodeAborted {
		t.Fatalf("err = %v, want CodeAborted", err)
	}
	if environments.updateCalls != 0 {
		t.Fatalf("service UpdateEnvironment called %d times, want 0", environments.updateCalls)
	}
}

func TestServer_UpdateEnvironment_RejectsAMaskThatIsEmptyUnknownOrNotUpdatable(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
	}{
		{name: "empty mask", paths: nil},
		{name: "unknown path", paths: []string{"nope"}},
		{name: "id is not updatable", paths: []string{"id"}},
		{name: "cluster_id is not updatable", paths: []string{"cluster_id"}},
		{name: "name next to a read-only path", paths: []string{"name", "etag"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1"}}
			s := newFullProjectTestServer(&fakeProjectService{}, environments)

			// Act
			_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Name: "qa", EnvironmentId: "x"}, tt.paths...)))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want CodeInvalidArgument", err)
			}
			if environments.updateCalls != 0 {
				t.Fatalf("service UpdateEnvironment called %d times, want 0", environments.updateCalls)
			}
		})
	}
}

func TestServer_UpdateEnvironment_SetsLabelsKeepingTheCurrentName(t *testing.T) {
	// Arrange
	labels := map[string]string{managedlabel.Key: "stack-a"}
	environments := &fakeEnvironmentService{
		getResult:    projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging"},
		updateResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging", Labels: labels},
	}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	resp, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Labels: labels}, "labels")))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "staging", environments.gotUpdateName)
	require.Equal(t, labels, environments.gotUpdateLabels)
	require.Equal(t, labels, resp.GetLabels())
}

func TestServer_UpdateEnvironment_RenameKeepsTheCurrentLabels(t *testing.T) {
	// Arrange
	current := map[string]string{managedlabel.Key: "stack-a"}
	environments := &fakeEnvironmentService{
		getResult:    projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging", Labels: current},
		updateResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "qa", Labels: current},
	}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	// Act
	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequest("proj-1", "env-1", "qa")))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "qa", environments.gotUpdateName)
	require.Equal(t, current, environments.gotUpdateLabels)
}

func TestServer_UpdateEnvironment_ChangesNameAndLabelsTogether(t *testing.T) {
	labels := map[string]string{managedlabel.Key: "stack-b"}
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Name: "qa", Labels: labels}, "name", "labels")))

	require.NoError(t, err)
	require.Equal(t, "qa", environments.gotUpdateName)
	require.Equal(t, labels, environments.gotUpdateLabels)
}

func TestServer_UpdateEnvironment_ClearsLabelsWhenTheMaskNamesThemAndTheyAreEmpty(t *testing.T) {
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{
		ID: "env-1", ProjectID: "proj-1", Name: "staging", Labels: map[string]string{managedlabel.Key: "stack-a"},
	}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{}, "labels")))

	require.NoError(t, err)
	require.Empty(t, environments.gotUpdateLabels)
}

func TestServer_UpdateEnvironment_RejectsALabelOtherThanTheReservedKey(t *testing.T) {
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Labels: map[string]string{"team": "x"}}, "labels")))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, environments.updateCalls)
}

func TestServer_UpdateEnvironment_LabelsOnlyMaskDoesNotRequireAName(t *testing.T) {
	environments := &fakeEnvironmentService{getResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "staging"}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	_, err := s.UpdateEnvironment(connecttest.WithRequest(t, context.Background(), updateEnvironmentRequestWith("proj-1", "env-1", &projectv1.Environment{Name: "", Labels: map[string]string{managedlabel.Key: "m"}}, "labels")))

	require.NoError(t, err)
}

func TestServer_CreateEnvironment_PassesLabelsToTheService(t *testing.T) {
	labels := map[string]string{managedlabel.Key: "stack-a"}
	environments := &fakeEnvironmentService{createResult: projectrepo.Environment{ID: "env-1", ProjectID: "proj-1", Name: "production", Labels: labels}}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	resp, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production", Labels: labels})))

	require.NoError(t, err)
	require.Equal(t, labels, environments.gotCreateLabels)
	require.Equal(t, labels, resp.GetLabels())
}

func TestServer_CreateEnvironment_RejectsALabelOtherThanTheReservedKey(t *testing.T) {
	environments := &fakeEnvironmentService{}
	s := newFullProjectTestServer(&fakeProjectService{}, environments)

	_, err := s.CreateEnvironment(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&projectv1.CreateEnvironmentRequest{ProjectId: "proj-1", Name: "production", Labels: map[string]string{"team": "x"}})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Empty(t, environments.gotCreateProjectID)
}
