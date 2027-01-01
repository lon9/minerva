package project_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/projectrepo"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// fakeProjectStates is an in-memory double for the subset of *project.Service
// GetProjectState needs.
type fakeProjectStates struct {
	projects map[string]projectrepo.Project
	err      error
	calls    int
}

func (f *fakeProjectStates) GetProject(_ context.Context, id string) (projectrepo.Project, error) {
	f.calls++
	if f.err != nil {
		return projectrepo.Project{}, f.err
	}
	p, ok := f.projects[id]
	if !ok {
		return projectrepo.Project{}, projectrepo.ErrNotFound
	}
	return p, nil
}

func newGetProjectStateRequest(projectID string, headers map[string]string) *projectv1.GetProjectStateRequest {
	req := &projectv1.GetProjectStateRequest{ProjectId: projectID}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

var trustedSystemServiceHeaders = map[string]string{
	forwardauth.HeaderPrincipalType:                 "service_account",
	forwardauth.HeaderPrincipalID:                   "application-sa",
	forwardauth.HeaderPrincipalTrustedSystemService: "true",
}

func TestPlatformServer_GetProjectState_ReportsDeletedOnlyForTheTombstoneState(t *testing.T) {
	tests := []struct {
		name            string
		state           projectrepo.ProjectState
		want            bool
		deleteRequested bool
		deleting        bool
	}{
		{"active", projectrepo.StateActive, false, false, false},
		{"delete requested", projectrepo.StateDeleteRequested, false, true, false},
		{"deleting", projectrepo.StateDeleting, false, false, true},
		{"deleted", projectrepo.StateDeleted, true, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			states := &fakeProjectStates{projects: map[string]projectrepo.Project{"p-1": {ID: "p-1", State: tc.state}}}
			srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, states)
			if err != nil {
				t.Fatalf("NewPlatformServer: %v", err)
			}

			// Act
			resp, err := srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest("p-1", trustedSystemServiceHeaders)))

			// Assert
			if err != nil {
				t.Fatalf("GetProjectState: %v", err)
			}
			if resp.GetDeleted() != tc.want {
				t.Fatalf("deleted = %v, want %v", resp.GetDeleted(), tc.want)
			}
			if resp.GetDeleteRequested() != tc.deleteRequested {
				t.Fatalf("delete_requested = %v, want %v", resp.GetDeleteRequested(), tc.deleteRequested)
			}
			if resp.GetDeleting() != tc.deleting {
				t.Fatalf("deleting = %v, want %v", resp.GetDeleting(), tc.deleting)
			}
		})
	}
}

func TestPlatformServer_GetProjectState_ReportsNotDeletedForAnUnknownProject(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	resp, err := srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest("missing", trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("GetProjectState: %v, want no NotFound (existence must not be distinguishable)", err)
	}
	if resp.GetDeleted() {
		t.Fatal("deleted = true for an unknown project, want false")
	}
}

func TestPlatformServer_GetProjectState_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	states := &fakeProjectStates{}
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, states)
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest("", trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want InvalidArgument (err: %v)", connect.CodeOf(err), err)
	}
	if states.calls != 0 {
		t.Fatalf("GetProject calls = %d, want 0", states.calls)
	}
}

func TestPlatformServer_GetProjectState_DeniesEveryCallerThatIsNeitherOperatorNorTrusted(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			states := &fakeProjectStates{}
			srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, states)
			if err != nil {
				t.Fatalf("NewPlatformServer: %v", err)
			}

			// Act
			_, err = srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest("p-1", tc.headers)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if states.calls != 0 {
				t.Fatalf("GetProject calls = %d, want 0 (denied before the lookup)", states.calls)
			}
		})
	}
}

func TestPlatformServer_GetProjectState_MapsARepositoryErrorToInternal(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{err: errors.New("db down")})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest("p-1", trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal (err: %v)", connect.CodeOf(err), err)
	}
}

func TestNewPlatformServer_RefusesANilProjectStateReader(t *testing.T) {
	if _, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, nil); err == nil {
		t.Fatal("NewPlatformServer with a nil state reader succeeded, want an error")
	}
}

func TestPlatformServer_GetProjectState_ReturnsTheProjectsWorkloadCluster(t *testing.T) {
	// Arrange
	states := &fakeProjectStates{projects: map[string]projectrepo.Project{
		"p-1": {ID: "p-1", State: projectrepo.StateActive, ClusterID: "alpha"},
	}}
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, states)
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	resp, err := srv.GetProjectState(connecttest.WithRequest(t, context.Background(), newGetProjectStateRequest("p-1", trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("GetProjectState: %v", err)
	}
	if got := resp.GetClusterId(); got != "alpha" {
		t.Fatalf("cluster_id = %q, want alpha", got)
	}
}
