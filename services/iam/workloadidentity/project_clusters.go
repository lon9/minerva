package workloadidentity

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// projectPlatformClient is the subset of
// projectv1.ProjectPlatformAdminServiceClient ProjectClusterIssuers needs.
type projectPlatformClient interface {
	ListClusters(ctx context.Context, in *projectv1.ListClustersRequest, opts ...grpc.CallOption) (*projectv1.ListClustersResponse, error)
}

// ProjectClusterIssuers reads the workload clusters' issuers from Project
// Service (ADR-0097), which owns the cluster list.
type ProjectClusterIssuers struct {
	client projectPlatformClient
}

func NewProjectClusterIssuers(client projectPlatformClient) *ProjectClusterIssuers {
	return &ProjectClusterIssuers{client: client}
}

// ListClusterIssuers returns every registered cluster. A DRAINING cluster
// only stops taking new Projects; the workloads already on it still hold
// tokens and bindings, so it is included.
func (p *ProjectClusterIssuers) ListClusterIssuers(ctx context.Context) ([]ClusterIssuer, error) {
	resp, err := p.client.ListClusters(ctx, &projectv1.ListClustersRequest{})
	if err != nil {
		return nil, fmt.Errorf("workloadidentity: list clusters: %w", err)
	}
	out := make([]ClusterIssuer, 0, len(resp.GetClusters()))
	for _, c := range resp.GetClusters() {
		out = append(out, ClusterIssuer{ClusterID: c.GetClusterId(), Issuer: c.GetOidcIssuer(), JWKSURL: c.GetJwksUrl()})
	}
	return out, nil
}
