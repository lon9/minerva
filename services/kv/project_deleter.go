package kv

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// ProjectKVDeleter removes every KVStore of a Project in response to Project Service's
// OnProjectDeleted cascade (ADR-0074). The Secrets are owned by their KVStore and go with it.
type ProjectKVDeleter struct {
	client client.Client
}

// ProjectKVDeleterOption customises a ProjectKVDeleter.
type ProjectKVDeleterOption func(*ProjectKVDeleter)

func NewProjectKVDeleter(c client.Client, opts ...ProjectKVDeleterOption) *ProjectKVDeleter {
	d := &ProjectKVDeleter{client: c}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// DeleteProjectKVStores deletes the project's KVStores on the cluster of ctx, which the caller
// chooses, and returns how many it found. KVStores still terminating (the Orchestrator's finalizer is waiting for the Pod) count,
// so the caller keeps polling until a pass finds none. It is idempotent, and one failing
// KVStore fails the pass rather than reporting a partial cleanup as done.
func (d *ProjectKVDeleter) DeleteProjectKVStores(ctx context.Context, projectID string) (int, error) {
	if projectID == "" {
		return 0, invalidArgument("project_id must not be empty")
	}
	return d.deleteOnCluster(ctx, projectID)
}

func (d *ProjectKVDeleter) deleteOnCluster(ctx context.Context, projectID string) (int, error) {
	var list paasv1beta1.KVStoreList
	if err := d.client.List(ctx, &list, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return 0, fmt.Errorf("kv: list kvstores: %w", err)
	}
	for i := range list.Items {
		kv := &list.Items[i]
		if kv.DeletionTimestamp != nil {
			continue
		}
		if err := d.client.Delete(ctx, kv); err != nil && !apierrors.IsNotFound(err) {
			return 0, fmt.Errorf("kv: delete kvstore %s: %w", kv.Name, err)
		}
	}
	return len(list.Items), nil
}
