package envensure

import (
	"context"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// projectEnvironmentClient is the subset of projectv1.ProjectServiceClient the
// directory needs. The client is authenticated as the calling service's own
// trusted ServiceAccount, which holds only project.environments.reader on the
// projects that enabled the service (ADR-0059 Decision 2).
type projectEnvironmentClient interface {
	GetEnvironment(ctx context.Context, in *projectv1.GetEnvironmentRequest, opts ...grpc.CallOption) (*projectv1.Environment, error)
}

// ProjectDirectory implements Directory over Project Service.
type ProjectDirectory struct {
	client projectEnvironmentClient
}

var _ Directory = (*ProjectDirectory)(nil)

// NewProjectDirectory wraps a Project Service client.
func NewProjectDirectory(c projectEnvironmentClient) *ProjectDirectory {
	return &ProjectDirectory{client: c}
}

// GetEnvironment resolves the environment. Only NOT_FOUND means "does not
// exist"; a permission failure or outage is returned as itself so a missing
// role grant is not mistaken for a missing environment.
func (d *ProjectDirectory) GetEnvironment(ctx context.Context, projectID, environmentID string) (Info, error) {
	env, err := d.client.GetEnvironment(ctx, &projectv1.GetEnvironmentRequest{ProjectId: projectID, EnvironmentId: environmentID})
	if status.Code(err) == codes.NotFound {
		return Info{}, ErrEnvironmentNotFound
	}
	if err != nil {
		return Info{}, fmt.Errorf("get environment %s from project service: %w", environmentID, err)
	}
	if env.GetProjectId() != projectID {
		return Info{}, ErrEnvironmentNotFound
	}
	return Info{ID: env.GetEnvironmentId(), ProjectID: env.GetProjectId(), Name: env.GetName(), ClusterID: env.GetClusterId(), ClusterArch: env.GetClusterArch()}, nil
}
