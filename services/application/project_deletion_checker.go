package application

import (
	"context"

	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// platformStateClient is the subset of ProjectPlatformAdminService's client the checker needs.
type platformStateClient interface {
	GetProjectState(context.Context, *projectv1.GetProjectStateRequest, ...grpc.CallOption) (*projectv1.GetProjectStateResponse, error)
}

// ProjectDeletionStateChecker asks Project Service whether a Project is
// deletion reserved.
type ProjectDeletionStateChecker struct{ client platformStateClient }

var _ ProjectDeletionChecker = (*ProjectDeletionStateChecker)(nil)

// NewProjectDeletionStateChecker wires the checker over Project Service.
func NewProjectDeletionStateChecker(c platformStateClient) *ProjectDeletionStateChecker {
	return &ProjectDeletionStateChecker{client: c}
}

// DeletionRequested implements ProjectDeletionChecker.
func (c *ProjectDeletionStateChecker) DeletionRequested(ctx context.Context, projectID string) (bool, error) {
	resp, err := c.client.GetProjectState(ctx, &projectv1.GetProjectStateRequest{ProjectId: projectID})
	if err != nil {
		return false, err
	}
	return resp.GetDeleteRequested(), nil
}
