package routing

import (
	"context"
	"fmt"
	"sync"

	"google.golang.org/grpc"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// projectGetter is the slice of ProjectServiceClient the resolver uses.
type projectGetter interface {
	GetProject(ctx context.Context, in *projectv1.GetProjectRequest, opts ...grpc.CallOption) (*projectv1.Project, error)
}

// ProjectClusterResolver resolves a Project's workload cluster through Project
// Service. The cluster is assigned once at creation and never changes
// (ADR-0097), so a resolved value is cached for the life of the process.
type ProjectClusterResolver struct {
	projects projectGetter
	cache    sync.Map // project id -> cluster id
}

var _ ClusterResolver = (*ProjectClusterResolver)(nil)

// NewProjectClusterResolver wires a ProjectClusterResolver.
func NewProjectClusterResolver(projects projectGetter) *ProjectClusterResolver {
	return &ProjectClusterResolver{projects: projects}
}

// ClusterID returns the cluster of projectID. Failures and an empty cluster are
// not cached.
func (r *ProjectClusterResolver) ClusterID(ctx context.Context, projectID string) (string, error) {
	if id, ok := r.cache.Load(projectID); ok {
		return id.(string), nil
	}
	resp, err := r.projects.GetProject(ctx, &projectv1.GetProjectRequest{ProjectId: projectID})
	if err != nil {
		return "", fmt.Errorf("routing: get project %s: %w", projectID, err)
	}
	clusterID := resp.GetClusterId()
	if clusterID == "" {
		return "", fmt.Errorf("routing: project service returned no cluster for project %s", projectID)
	}
	r.cache.Store(projectID, clusterID)
	return clusterID, nil
}
