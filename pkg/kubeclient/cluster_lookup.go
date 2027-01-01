package kubeclient

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/lon9/minerva/pkg/envensure"
)

// EnvironmentClusterLookup is the one place that answers "which workload
// cluster does this Environment live on" (ADR-0097: a Project and everything
// in it share a cluster). It returns ErrScopeNotFound when the Environment does
// not exist in the Project.
type EnvironmentClusterLookup func(ctx context.Context, projectID, environmentID string) (clusterID string, err error)

type environmentKey struct{ projectID, environmentID string }

// NewEnvironmentClusterLookup resolves through Project Service's environment
// directory. A resolved cluster is cached for the life of the process: the
// cluster of a Project is fixed at creation and never changes (ADR-0097).
// Failures are not cached, so an Environment created a moment later is found.
func NewEnvironmentClusterLookup(dir envensure.Directory) EnvironmentClusterLookup {
	var cache sync.Map // environmentKey -> cluster ID
	return func(ctx context.Context, projectID, environmentID string) (string, error) {
		key := environmentKey{projectID, environmentID}
		if id, ok := cache.Load(key); ok {
			return id.(string), nil
		}
		info, err := dir.GetEnvironment(ctx, projectID, environmentID)
		if errors.Is(err, envensure.ErrEnvironmentNotFound) {
			return "", ErrScopeNotFound
		}
		if err != nil {
			return "", err
		}
		if info.ClusterID == "" {
			return "", fmt.Errorf("kubeclient: project service returned no cluster for environment %s", environmentID)
		}
		cache.Store(key, info.ClusterID)
		return info.ClusterID, nil
	}
}
