package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// deletedProjectEnvironmentDeleter is the subset of *EnvironmentDeleter the cascade needs. It is
// not DeleteEnvironment, which refuses what only a tenant's own delete should be refused for.
type deletedProjectEnvironmentDeleter interface {
	DeleteEnvironmentOfDeletedProject(ctx context.Context, projectID, environmentID string) error
}

// ProjectEnvironmentDeleter removes every Environment of a Project in response
// to Project Service's OnProjectDeleted cascade (ADR-0074). Each Environment
// goes through EnvironmentDeleter, so the Orchestrator's finalizer deletes the
// Namespace and the quota and webhook Secret bookkeeping stays in one place.
type ProjectEnvironmentDeleter struct {
	client         client.Client
	environments   deletedProjectEnvironmentDeleter
	clusterTimeout time.Duration
}

// DefaultProjectClusterTimeout bounds one pass, so that a cluster that hangs cannot hold it.
const DefaultProjectClusterTimeout = 30 * time.Second

// WithProjectClusterTimeout overrides DefaultProjectClusterTimeout.
func WithProjectClusterTimeout(d time.Duration) ProjectEnvironmentDeleterOption {
	return func(p *ProjectEnvironmentDeleter) { p.clusterTimeout = d }
}

// ProjectEnvironmentDeleterOption customises a ProjectEnvironmentDeleter.
type ProjectEnvironmentDeleterOption func(*ProjectEnvironmentDeleter)

func NewProjectEnvironmentDeleter(c client.Client, environments deletedProjectEnvironmentDeleter, opts ...ProjectEnvironmentDeleterOption) *ProjectEnvironmentDeleter {
	d := &ProjectEnvironmentDeleter{client: c, environments: environments, clusterTimeout: DefaultProjectClusterTimeout}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// DeleteProjectEnvironments deletes the project's Environments on the cluster of
// ctx, which the caller chooses, and returns how many it found. Environments still
// terminating (their Namespace is going) count, so the caller keeps polling until a
// pass finds none. It is idempotent, and one failing Environment fails the pass
// rather than reporting a partial cleanup as done.
func (d *ProjectEnvironmentDeleter) DeleteProjectEnvironments(ctx context.Context, projectID string) (int, error) {
	if projectID == "" {
		return 0, invalidArgument("project_id must not be empty")
	}
	ctx, cancel := context.WithTimeout(ctx, d.clusterTimeout)
	defer cancel()
	return d.deleteOnCluster(ctx, projectID)
}

func (d *ProjectEnvironmentDeleter) deleteOnCluster(ctx context.Context, projectID string) (int, error) {
	// The poll repeats until the project is gone, so ask the apiserver for this
	// project's Environments (labelled when envensure creates them) instead of
	// reading every Environment of the cluster.
	var envs paasv1beta1.EnvironmentList
	if err := d.client.List(ctx, &envs, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return 0, fmt.Errorf("application: list environments: %w", err)
	}
	found := 0
	seen := map[string]bool{}
	for _, env := range envs.Items {
		if env.Spec.ProjectID != projectID {
			continue
		}
		found++
		seen[paasv1beta1.NamespaceName(env.Spec.EnvironmentID)] = true
		if err := d.environments.DeleteEnvironmentOfDeletedProject(ctx, projectID, env.Spec.EnvironmentID); err != nil {
			return 0, err
		}
	}
	lingering, err := d.lingeringNamespaces(ctx, projectID, seen)
	if err != nil {
		return 0, err
	}
	return found + lingering, nil
}

// lingeringNamespaces counts the project's Environment Namespaces that outlive
// their Environment CRD. The CRD is released before its Namespace finishes
// terminating, so counting CRDs alone would report DONE too early (ADR-0074).
// Namespaces in seen were already counted through their CRD.
func (d *ProjectEnvironmentDeleter) lingeringNamespaces(ctx context.Context, projectID string, seen map[string]bool) (int, error) {
	var namespaces corev1.NamespaceList
	if err := d.client.List(ctx, &namespaces, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return 0, fmt.Errorf("application: list namespaces: %w", err)
	}
	n := 0
	envPrefix := paasv1beta1.NamespaceName("")
	for _, ns := range namespaces.Items {
		// Other Namespaces of the project (e.g. Storage's) have their own owner.
		if strings.HasPrefix(ns.Name, envPrefix) && !seen[ns.Name] {
			n++
		}
	}
	return n, nil
}
