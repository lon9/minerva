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

type fakeEnvironmentGetter struct {
	envs  map[string]projectrepo.Environment
	err   error
	calls int
}

func (f *fakeEnvironmentGetter) Get(_ context.Context, id string) (projectrepo.Environment, error) {
	f.calls++
	if f.err != nil {
		return projectrepo.Environment{}, f.err
	}
	e, ok := f.envs[id]
	if !ok {
		return projectrepo.Environment{}, projectrepo.ErrNotFound
	}
	return e, nil
}

func newPlacementServer(t *testing.T, g *fakeEnvironmentGetter) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithEnvironmentPlacementReader(g))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func placementRequest(id string, headers map[string]string) *projectv1.GetEnvironmentPlacementRequest {
	req := &projectv1.GetEnvironmentPlacementRequest{EnvironmentId: id}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestPlatformServer_GetEnvironmentPlacement_ReturnsProjectAndCluster(t *testing.T) {
	// Arrange
	ids := uuids(2)
	g := &fakeEnvironmentGetter{envs: map[string]projectrepo.Environment{ids[0]: {ID: ids[0], ProjectID: ids[1], ClusterID: "wl2"}}}
	srv := newPlacementServer(t, g)

	// Act
	resp, err := srv.GetEnvironmentPlacement(connecttest.WithRequest(t, context.Background(), placementRequest(ids[0], trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("GetEnvironmentPlacement: %v", err)
	}
	if resp.GetProjectId() != ids[1] || resp.GetClusterId() != "wl2" {
		t.Fatalf("got %v, want project %s on wl2", resp, ids[1])
	}
}

func TestPlatformServer_GetEnvironmentPlacement_DeniesCallersThatAreNotTrustedSystemServices(t *testing.T) {
	// Arrange
	g := &fakeEnvironmentGetter{}
	srv := newPlacementServer(t, g)
	tenant := map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}

	// Act
	_, err := srv.GetEnvironmentPlacement(connecttest.WithRequest(t, context.Background(), placementRequest(uuids(1)[0], tenant)))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("code = %v, want PermissionDenied (err: %v)", connect.CodeOf(err), err)
	}
	if g.calls != 0 {
		t.Fatal("repository was queried for a denied caller")
	}
}

func TestPlatformServer_GetEnvironmentPlacement_MapsLookupFailures(t *testing.T) {
	tests := []struct {
		name string
		id   string
		err  error
		want connect.Code
	}{
		{"unknown environment", uuids(1)[0], nil, connect.CodeNotFound},
		{"malformed id", "not-a-uuid", nil, connect.CodeInvalidArgument},
		{"repository failure", uuids(1)[0], errors.New("db down"), connect.CodeInternal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			srv := newPlacementServer(t, &fakeEnvironmentGetter{err: tc.err})

			// Act
			_, err := srv.GetEnvironmentPlacement(connecttest.WithRequest(t, context.Background(), placementRequest(tc.id, trustedSystemServiceHeaders)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
		})
	}
}

func TestPlatformServer_GetEnvironmentPlacement_IsUnimplementedWithoutAReader(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.GetEnvironmentPlacement(connecttest.WithRequest(t, context.Background(), placementRequest(uuids(1)[0], trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}
