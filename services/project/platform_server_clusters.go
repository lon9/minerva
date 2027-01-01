package project

import (
	"context"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// clusterLister reads the registered workload clusters:
// *projectrepo.ClusterRepository.
type clusterLister interface {
	List(ctx context.Context) ([]projectrepo.Cluster, error)
	ReservedUsage(ctx context.Context) (map[string]projectrepo.ClusterUsage, error)
}

// WithClusterLister enables ListClusters. Without it the RPC returns
// Unimplemented.
func WithClusterLister(l clusterLister) PlatformOption {
	return func(s *PlatformServer) { s.clusters = l }
}

// ListClusters returns the registered workload clusters in registration order
// (ADR-0097) so IAM can resolve a token's issuer to its JWKS. Only issuer and
// URLs are exposed - no credentials - and the guard is an Operator or a trusted
// system service (ADR-0127), as for the other read-only platform lookups.
func (s *PlatformServer) ListClusters(ctx context.Context, req *projectv1.ListClustersRequest) (*projectv1.ListClustersResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.clusters == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "cluster listing is not enabled")
	}
	clusters, err := s.clusters.List(ctx)
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	reserved, err := s.clusters.ReservedUsage(ctx)
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	infos := make([]*projectv1.ClusterInfo, 0, len(clusters))
	for _, cl := range clusters {
		infos = append(infos, clusterInfo(cl, reserved[cl.ID]))
	}
	return &projectv1.ListClustersResponse{Clusters: infos}, nil
}

func clusterInfo(cl projectrepo.Cluster, used projectrepo.ClusterUsage) *projectv1.ClusterInfo {
	info := &projectv1.ClusterInfo{
		ClusterId:             cl.ID,
		Arch:                  cl.Arch,
		ApiServerUrl:          cl.APIServerURL,
		OidcIssuer:            cl.OIDCIssuer,
		JwksUrl:               cl.JWKSURL,
		State:                 string(cl.State),
		PlacementUnits:        int32(cl.PlacementUnits),
		CapacityUnits:         int32(cl.CapacityUnits),
		FunctionPlacement:     int32(cl.FunctionPlacement),
		FunctionCapacity:      int32(cl.FunctionCapacity),
		ReservedUnits:         int32(used.Units),
		ReservedFunctions:     int32(used.Functions),
		Verified:              cl.Verified(),
		ConnectionFingerprint: cl.ConnectionFingerprint(),
	}
	if !cl.VerifiedAt.IsZero() {
		info.VerifyTime = timestamppb.New(cl.VerifiedAt)
	}
	return info
}

// clusterInfoByID reads one cluster as ListClusters reports it.
func (s *PlatformServer) clusterInfoByID(ctx context.Context, id string) (*projectv1.ClusterInfo, error) {
	clusters, err := s.clusters.List(ctx)
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	reserved, err := s.clusters.ReservedUsage(ctx)
	if err != nil {
		return nil, connecterr.Internal(ctx, nil, "project", err)
	}
	for _, cl := range clusters {
		if cl.ID == id {
			return clusterInfo(cl, reserved[id]), nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, "cluster not found")
}
