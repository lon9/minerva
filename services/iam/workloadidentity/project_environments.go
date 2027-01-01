package workloadidentity

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// environmentPlacementClient is the subset of
// projectv1.ProjectPlatformAdminServiceClient ProjectEnvironmentLookup needs.
type environmentPlacementClient interface {
	GetEnvironmentPlacement(ctx context.Context, in *projectv1.GetEnvironmentPlacementRequest, opts ...grpc.CallOption) (*projectv1.GetEnvironmentPlacementResponse, error)
}

// ProjectEnvironmentLookup resolves Environments through Project Service's
// platform RPC (ADR-0132), which owns Environment placement.
type ProjectEnvironmentLookup struct {
	client environmentPlacementClient
}

func NewProjectEnvironmentLookup(client environmentPlacementClient) *ProjectEnvironmentLookup {
	return &ProjectEnvironmentLookup{client: client}
}

// LookupEnvironment returns ErrEnvironmentNotFound when Project Service has no
// such Environment; any other failure is returned wrapped.
func (p *ProjectEnvironmentLookup) LookupEnvironment(ctx context.Context, environmentID string) (EnvironmentPlacement, error) {
	resp, err := p.client.GetEnvironmentPlacement(ctx, &projectv1.GetEnvironmentPlacementRequest{EnvironmentId: environmentID})
	if status.Code(err) == codes.NotFound {
		return EnvironmentPlacement{}, ErrEnvironmentNotFound
	}
	if err != nil {
		return EnvironmentPlacement{}, fmt.Errorf("workloadidentity: get environment placement: %w", err)
	}
	return EnvironmentPlacement{ProjectID: resp.GetProjectId(), ClusterID: resp.GetClusterId()}, nil
}
