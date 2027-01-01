package workloadidentity

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

type fakeProjectPlatform struct {
	resp *projectv1.ListClustersResponse
	err  error
}

func (f fakeProjectPlatform) ListClusters(context.Context, *projectv1.ListClustersRequest, ...grpc.CallOption) (*projectv1.ListClustersResponse, error) {
	return f.resp, f.err
}

func TestProjectClusterIssuers_MapsEveryClusterIncludingDrainingOnes(t *testing.T) {
	// Arrange: workloads keep running on a DRAINING cluster, so its tokens must
	// still verify.
	c := NewProjectClusterIssuers(fakeProjectPlatform{resp: &projectv1.ListClustersResponse{Clusters: []*projectv1.ClusterInfo{
		{ClusterId: "default", OidcIssuer: "https://oidc.a", JwksUrl: "https://oidc.a/jwks", State: "ACTIVE"},
		{ClusterId: "west", OidcIssuer: "https://oidc.b", JwksUrl: "https://oidc.b/jwks", State: "DRAINING"},
	}}})

	// Act
	got, err := c.ListClusterIssuers(context.Background())

	// Assert
	require.NoError(t, err)
	assert.Equal(t, []ClusterIssuer{
		{ClusterID: "default", Issuer: "https://oidc.a", JWKSURL: "https://oidc.a/jwks"},
		{ClusterID: "west", Issuer: "https://oidc.b", JWKSURL: "https://oidc.b/jwks"},
	}, got)
}

func TestProjectClusterIssuers_ReturnsTheUpstreamError(t *testing.T) {
	// Arrange
	c := NewProjectClusterIssuers(fakeProjectPlatform{err: errors.New("unavailable")})

	// Act
	_, err := c.ListClusterIssuers(context.Background())

	// Assert
	assert.Error(t, err)
}

// A STANDBY cluster is trusted from registration (ADR-0146 section 2): its
// acceptance check has to exchange a Workload Identity token.
func TestProjectClusterIssuers_IncludeAStandbyCluster(t *testing.T) {
	issuers := NewProjectClusterIssuers(&fakeProjectPlatform{resp: &projectv1.ListClustersResponse{Clusters: []*projectv1.ClusterInfo{
		{ClusterId: "spare", OidcIssuer: "https://oidc.spare", JwksUrl: "https://oidc.spare/jwks", State: "STANDBY"},
	}}})

	got, err := issuers.ListClusterIssuers(context.Background())

	if err != nil || len(got) != 1 || got[0].ClusterID != "spare" {
		t.Fatalf("issuers = %+v, err %v; want the standby cluster", got, err)
	}
}
