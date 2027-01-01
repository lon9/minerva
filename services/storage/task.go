package storage

import (
	"context"
	"errors"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// labelTaskID names the Task that owns a Bucket and deletes it when it closes
// (ADR-0157).
const labelTaskID = "paas.dev/task-id"

// PurgeTask deletes the Buckets taskID owns, the way DeleteBucket does: they can
// be restored during the grace period, so nothing is left to wait for.
func (s *Service) PurgeTask(ctx context.Context, projectID, taskID string) (int, error) {
	if err := validateProjectID(projectID); err != nil {
		return 0, err
	}
	if taskID == "" {
		return 0, invalidArgument("task_id must not be empty")
	}
	var list paasv1beta1.BucketList
	if err := s.client.List(ctx, &list, client.InNamespace(NamespaceName(projectID)), client.MatchingLabels{labelTaskID: taskID}); err != nil {
		return 0, fmt.Errorf("storage: list task buckets: %w", err)
	}
	for i := range list.Items {
		b := &list.Items[i]
		if b.Spec.ProjectID != projectID || b.DeletionTimestamp != nil {
			continue
		}
		if _, err := s.DeleteBucket(ctx, projectID, b.Name); err != nil && !errors.Is(err, ErrBucketNotFound) {
			return 0, fmt.Errorf("storage: delete task bucket %s: %w", b.Name, err)
		}
	}
	return 0, nil
}
