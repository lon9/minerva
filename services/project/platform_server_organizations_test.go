package project_test

import (
	"context"
	"reflect"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// fakeProjectOrganizations answers from a fixed project -> organization map and
// leaves unknown projects out, as the repository does.
type fakeProjectOrganizations struct {
	orgs  map[string]string
	err   error
	calls int
}

func (f *fakeProjectOrganizations) OrganizationIDs(_ context.Context, ids []string) (map[string]string, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, id := range ids {
		if org, ok := f.orgs[id]; ok {
			out[id] = org
		}
	}
	return out, nil
}

func newOrganizationsRequest(projectIDs []string, headers map[string]string) *projectv1.GetProjectOrganizationsRequest {
	req := &projectv1.GetProjectOrganizationsRequest{ProjectIds: projectIDs}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func newOrganizationsServer(t *testing.T, reader *fakeProjectOrganizations) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithProjectOrganizationReader(reader))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func TestPlatformServer_GetProjectOrganizations_DeniesEveryCallerThatIsNeitherOperatorNorTrusted(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"tenant service account", map[string]string{
			forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa",
		}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			reader := &fakeProjectOrganizations{}
			srv := newOrganizationsServer(t, reader)

			// Act
			_, err := srv.GetProjectOrganizations(connecttest.WithRequest(t, context.Background(), newOrganizationsRequest([]string{uuid.New().String()}, tc.headers)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if reader.calls != 0 {
				t.Fatal("repository was queried for a denied caller")
			}
		})
	}
}

func TestPlatformServer_GetProjectOrganizations_ReturnsOnlyTheProjectsItKnows(t *testing.T) {
	// Arrange
	ids := uuids(3)
	reader := &fakeProjectOrganizations{orgs: map[string]string{ids[0]: "org-a", ids[2]: "org-b"}}
	srv := newOrganizationsServer(t, reader)

	// Act
	resp, err := srv.GetProjectOrganizations(connecttest.WithRequest(t, context.Background(), newOrganizationsRequest(ids, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("GetProjectOrganizations: %v", err)
	}
	want := map[string]string{ids[0]: "org-a", ids[2]: "org-b"}
	if !reflect.DeepEqual(resp.GetOrganizationIds(), want) {
		t.Fatalf("organization_ids = %v, want %v (unknown projects are left out)", resp.GetOrganizationIds(), want)
	}
}

func TestPlatformServer_GetProjectOrganizations_RejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		ids  []string
	}{
		{"empty", nil},
		{"malformed id", []string{"not-a-uuid"}},
		{"too many ids", uuids(project.MaxFindMissingIDs + 1)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			reader := &fakeProjectOrganizations{}
			srv := newOrganizationsServer(t, reader)

			// Act
			_, err := srv.GetProjectOrganizations(connecttest.WithRequest(t, context.Background(), newOrganizationsRequest(tc.ids, trustedSystemServiceHeaders)))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("code = %v, want InvalidArgument (err: %v)", connect.CodeOf(err), err)
			}
			if reader.calls != 0 {
				t.Fatal("repository was queried for an invalid request")
			}
		})
	}
}

func TestPlatformServer_GetProjectOrganizations_IsUnimplementedWithoutAReader(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.GetProjectOrganizations(connecttest.WithRequest(t, context.Background(), newOrganizationsRequest([]string{uuid.New().String()}, trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented (err: %v)", connect.CodeOf(err), err)
	}
}

func TestPlatformServer_GetProjectOrganizations_HidesRepositoryErrors(t *testing.T) {
	// Arrange
	reader := &fakeProjectOrganizations{err: context.DeadlineExceeded}
	srv := newOrganizationsServer(t, reader)

	// Act
	_, err := srv.GetProjectOrganizations(connecttest.WithRequest(t, context.Background(), newOrganizationsRequest([]string{uuid.New().String()}, trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal (err: %v)", connect.CodeOf(err), err)
	}
}
