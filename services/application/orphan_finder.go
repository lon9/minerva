package application

import (
	"context"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"

	"google.golang.org/grpc"
)

// platformMissingClient is the subset of ProjectPlatformAdminServiceClient the
// adapter needs.
type platformMissingClient interface {
	FindMissingResources(ctx context.Context, in *projectv1.FindMissingResourcesRequest, opts ...grpc.CallOption) (*projectv1.FindMissingResourcesResponse, error)
}

// ProjectMissingFinder implements MissingFinder over Project Service's
// ProjectPlatformAdminService.
type ProjectMissingFinder struct{ client platformMissingClient }

var _ MissingFinder = (*ProjectMissingFinder)(nil)

func NewProjectMissingFinder(c platformMissingClient) *ProjectMissingFinder {
	return &ProjectMissingFinder{client: c}
}

func (f *ProjectMissingFinder) FindMissingResources(ctx context.Context, projectIDs, environmentIDs []string) ([]string, []string, error) {
	resp, err := f.client.FindMissingResources(ctx, &projectv1.FindMissingResourcesRequest{ProjectIds: projectIDs, EnvironmentIds: environmentIDs})
	if err != nil {
		return nil, nil, err
	}
	return resp.GetMissingProjectIds(), resp.GetMissingEnvironmentIds(), nil
}
