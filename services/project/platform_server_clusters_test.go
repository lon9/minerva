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

type fakeClusterLister struct {
	clusters []projectrepo.Cluster
	reserved map[string]projectrepo.ClusterUsage
	err      error
	calls    int
}

func (f *fakeClusterLister) ReservedUsage(context.Context) (map[string]projectrepo.ClusterUsage, error) {
	return f.reserved, f.err
}

func (f *fakeClusterLister) List(context.Context) ([]projectrepo.Cluster, error) {
	f.calls++
	return f.clusters, f.err
}

func newClustersServer(t *testing.T, lister *fakeClusterLister) *project.PlatformServer {
	t.Helper()
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{},
		project.WithClusterLister(lister))
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	return srv
}

func newListClustersRequest(headers map[string]string) *projectv1.ListClustersRequest {
	req := &projectv1.ListClustersRequest{}
	for k, v := range headers {
		connecttest.Header(req).Set(k, v)
	}
	return req
}

func TestPlatformServer_ListClusters_ReturnsEveryClusterInRegistrationOrder(t *testing.T) {
	// Arrange
	lister := &fakeClusterLister{clusters: []projectrepo.Cluster{
		{ID: "default", Arch: "amd64", APIServerURL: "https://a.example", OIDCIssuer: "https://oidc.a.example", JWKSURL: "https://oidc.a.example/jwks", State: projectrepo.ClusterActive, CapacityUnits: 50000},
		{ID: "west", Arch: "arm64", APIServerURL: "https://b.example", OIDCIssuer: "https://oidc.b.example", JWKSURL: "https://oidc.b.example/jwks", State: projectrepo.ClusterDraining,
			PlacementUnits: 800, CapacityUnits: 1000, FunctionPlacement: 80, FunctionCapacity: 100},
	}}
	lister.reserved = map[string]projectrepo.ClusterUsage{"default": {Units: 120, Functions: 7}}
	srv := newClustersServer(t, lister)

	// Act
	resp, err := srv.ListClusters(connecttest.WithRequest(t, context.Background(), newListClustersRequest(trustedSystemServiceHeaders)))

	// Assert
	if err != nil {
		t.Fatalf("ListClusters: %v", err)
	}
	got := resp.GetClusters()
	if len(got) != 2 || got[0].GetClusterId() != "default" || got[1].GetClusterId() != "west" {
		t.Fatalf("clusters = %v, want [default west] in order", got)
	}
	if got[0].GetReservedUnits() != 120 || got[1].GetReservedUnits() != 0 {
		t.Fatalf("reserved units = %d, %d, want 120, 0", got[0].GetReservedUnits(), got[1].GetReservedUnits())
	}
	if got[0].GetReservedFunctions() != 7 || got[1].GetReservedFunctions() != 0 {
		t.Fatalf("reserved functions = %d, %d, want 7, 0", got[0].GetReservedFunctions(), got[1].GetReservedFunctions())
	}
	west := got[1]
	if west.GetArch() != "arm64" || west.GetApiServerUrl() != "https://b.example" || west.GetOidcIssuer() != "https://oidc.b.example" ||
		west.GetJwksUrl() != "https://oidc.b.example/jwks" || west.GetState() != "DRAINING" || west.GetCapacityUnits() != 1000 {
		t.Fatalf("west = %v, fields not mapped", west)
	}
	if west.GetPlacementUnits() != 800 || west.GetFunctionPlacement() != 80 || west.GetFunctionCapacity() != 100 {
		t.Fatalf("west = %v, lines not mapped", west)
	}
}

func TestPlatformServer_ListClusters_DeniesEveryCallerThatIsNeitherOperatorNorTrusted(t *testing.T) {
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
			lister := &fakeClusterLister{}
			srv := newClustersServer(t, lister)

			// Act
			_, err := srv.ListClusters(connecttest.WithRequest(t, context.Background(), newListClustersRequest(tc.headers)))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if lister.calls != 0 {
				t.Fatal("repository was queried for a denied caller")
			}
		})
	}
}

func TestPlatformServer_ListClusters_ReturnsInternalWhenTheRepositoryFails(t *testing.T) {
	// Arrange
	srv := newClustersServer(t, &fakeClusterLister{err: errors.New("db down")})

	// Act
	_, err := srv.ListClusters(connecttest.WithRequest(t, context.Background(), newListClustersRequest(trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want Internal", connect.CodeOf(err))
	}
}

func TestPlatformServer_ListClusters_IsUnimplementedWithoutALister(t *testing.T) {
	// Arrange
	srv, err := project.NewPlatformServer(&fakeInternalProjectEnabler{}, &fakeProjectStates{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}

	// Act
	_, err = srv.ListClusters(connecttest.WithRequest(t, context.Background(), newListClustersRequest(trustedSystemServiceHeaders)))

	// Assert
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatalf("code = %v, want Unimplemented", connect.CodeOf(err))
	}
}
