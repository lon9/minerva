package project_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/project"
)

// fakeResourceExistence is an in-memory double for the repositories behind
// FindMissingResources: it returns the subset of the input that is absent.
type fakeResourceExistence struct {
	missingProjects     map[string]bool
	missingEnvironments map[string]bool
	err                 error
	projectCalls        int
	environmentCalls    int
}

func (f *fakeResourceExistence) FindMissingProjectIDs(_ context.Context, ids []string) ([]string, error) {
	f.projectCalls++
	if f.err != nil {
		return nil, f.err
	}
	return filterIDs(ids, f.missingProjects), nil
}

func (f *fakeResourceExistence) FindMissingEnvironmentIDs(_ context.Context, ids []string) ([]string, error) {
	f.environmentCalls++
	if f.err != nil {
		return nil, f.err
	}
	return filterIDs(ids, f.missingEnvironments), nil
}

func filterIDs(ids []string, set map[string]bool) []string {
	var out []string
	for _, id := range ids {
		if set[id] {
			out = append(out, id)
		}
	}
	return out
}

func newFindMissingRequest(projectIDs, environmentIDs []string, headers map[string]string) *projectv1.FindMissingResourcesRequest {
	req := &projectv1.FindMissingResourcesRequest{ProjectIds: projectIDs, EnvironmentIds: environmentIDs}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func newFindMissingServer(t *testing.T, existence *fakeResourceExistence) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithResourceExistenceChecker(existence))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func uuids(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = uuid.New().String()
	}
	return out
}

func TestPlatformServer_FindMissingResources_ReturnsOnlyTheMissingIDs(t *testing.T) {
	// Arrange
	ids := uuids(4)
	existence := &fakeResourceExistence{
		missingProjects:     map[string]bool{ids[1]: true},
		missingEnvironments: map[string]bool{ids[3]: true},
	}
	srv := newFindMissingServer(t, existence)

	// Act
	resp, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest(ids[:2], ids[2:], trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("FindMissingResources: %v", err)
	}
	if want := []string{ids[1]}; !reflect.DeepEqual(resp.GetMissingProjectIds(), want) {
		t.Fatalf("missing_project_ids = %v, want %v", resp.GetMissingProjectIds(), want)
	}
	if want := []string{ids[3]}; !reflect.DeepEqual(resp.GetMissingEnvironmentIds(), want) {
		t.Fatalf("missing_environment_ids = %v, want %v", resp.GetMissingEnvironmentIds(), want)
	}
}

func TestPlatformServer_FindMissingResources_DeduplicatesInputAndSkipsEmptyKinds(t *testing.T) {
	// Arrange
	id := uuid.New().String()
	existence := &fakeResourceExistence{missingProjects: map[string]bool{id: true}}
	srv := newFindMissingServer(t, existence)

	// Act
	resp, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest([]string{id, id}, nil, trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("FindMissingResources: %v", err)
	}
	if want := []string{id}; !reflect.DeepEqual(resp.GetMissingProjectIds(), want) {
		t.Fatalf("missing_project_ids = %v, want %v (duplicates removed)", resp.GetMissingProjectIds(), want)
	}
	if existence.environmentCalls != 0 {
		t.Fatalf("environment lookups = %d, want 0 when no environment_ids are sent", existence.environmentCalls)
	}
}

func TestPlatformServer_FindMissingResources_RejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		req  *projectv1.FindMissingResourcesRequest
	}{
		{"both lists empty", newFindMissingRequest(nil, nil, trustedSystemServiceHeaders)},
		{"malformed project id", newFindMissingRequest([]string{"not-a-uuid"}, nil, trustedSystemServiceHeaders)},
		{"malformed environment id", newFindMissingRequest(nil, []string{"not-a-uuid"}, trustedSystemServiceHeaders)},
		{"too many project ids", newFindMissingRequest(uuids(project.MaxFindMissingIDs+1), nil, trustedSystemServiceHeaders)},
		{"too many environment ids", newFindMissingRequest(nil, uuids(project.MaxFindMissingIDs+1), trustedSystemServiceHeaders)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			existence := &fakeResourceExistence{}
			srv := newFindMissingServer(t, existence)

			// Act
			_, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), tc.req))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("code = %v, want InvalidArgument (err: %v)", connect.CodeOf(err), err)
			}
			if existence.projectCalls+existence.environmentCalls != 0 {
				t.Fatal("repository was queried for an invalid request")
			}
		})
	}
}

func TestPlatformServer_FindMissingResources_AcceptsExactlyTheLimit(t *testing.T) {
	// Arrange
	srv := newFindMissingServer(t, &fakeResourceExistence{})

	// Act
	_, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest(uuids(project.MaxFindMissingIDs), uuids(project.MaxFindMissingIDs), trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("FindMissingResources at the limit: %v", err)
	}
}

func TestPlatformServer_FindMissingResources_DeniesEveryCallerThatIsNeitherOperatorNorTrusted(t *testing.T) {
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
			existence := &fakeResourceExistence{}
			srv := newFindMissingServer(t, existence)

			// Act
			_, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest([]string{uuid.New().String()}, nil, tc.headers)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if existence.projectCalls != 0 {
				t.Fatal("repository was queried for a denied caller")
			}
		})
	}
}

func TestPlatformServer_FindMissingResources_IsUnimplementedWithoutAChecker(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest([]string{uuid.New().String()}, nil, trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented (err: %v)", connect.CodeOf(err), err)
	}
}

func TestPlatformServer_FindMissingResources_HidesRepositoryErrors(t *testing.T) {
	// Arrange
	srv := newFindMissingServer(t, &fakeResourceExistence{err: errors.New("pq: connection refused to db-host-7")})

	// Act
	_, err := srv.FindMissingResources(connecttest.WithRequest(t, context.Background(), newFindMissingRequest([]string{uuid.New().String()}, nil, trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal (err: %v)", connect.CodeOf(err), err)
	}
	if got := fmt.Sprint(err); got != "internal: internal error" {
		t.Fatalf("error = %q, must not leak the repository error", got)
	}
}
