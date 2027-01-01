package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/svcoperator"
)

// volumePurgeTimeout bounds one PurgeTask pass, so that a cluster that hangs cannot hold it.
const volumePurgeTimeout = 30 * time.Second

var _ svcoperator.TaskPurger = (*VolumeService)(nil)

// PurgeTask deletes the Volumes a closed Task owns (ADR-0157, ADR-0176 decision 4) on the cluster
// of ctx, which the caller chooses. It is idempotent. A Volume that is protected or still mounted is
// not deleted: the others are, and a *svcoperator.TaskRefusal names what a user has to change.
// remaining counts Volumes still going away (their finalizer holds them until the PVC is gone).
func (s *VolumeService) PurgeTask(ctx context.Context, projectID, taskID string) (int, error) {
	if projectID == "" || taskID == "" {
		return 0, invalidArgument("project_id and task_id must not be empty")
	}
	ctx, cancel := context.WithTimeout(ctx, volumePurgeTimeout)
	defer cancel()
	remaining, refusals, err := s.purgeTaskOnCluster(ctx, projectID, taskID)
	return remaining, joinRefusals(refusals, err)
}

func (s *VolumeService) purgeTaskOnCluster(ctx context.Context, projectID, taskID string) (remaining int, refusals []string, err error) {
	var list paasv1beta1.VolumeList
	if err := s.client.List(ctx, &list, client.MatchingLabels{
		paasv1beta1.LabelProjectID: projectID, paasv1beta1.LabelVolumeTaskID: taskID,
	}); err != nil {
		return 0, nil, fmt.Errorf("application: list the volumes of task %s: %w", taskID, err)
	}
	for i := range list.Items {
		vol := &list.Items[i]
		if vol.DeletionTimestamp != nil {
			remaining++
			continue
		}
		if vol.Spec.DeletionProtection {
			refusals = append(refusals, fmt.Sprintf("volume %q has deletion protection: turn it off to let the task close", vol.Spec.Name))
			continue
		}
		users, err := s.volumeUsers(ctx, vol.Namespace)
		if err != nil {
			return 0, nil, err
		}
		if used := users[vol.Name]; len(used) > 0 {
			refusals = append(refusals, fmt.Sprintf("volume %q is mounted by %s: remove the mount to let the task close", vol.Spec.Name, strings.Join(used, ", ")))
			continue
		}
		if err := s.deleteVolume(ctx, vol); err != nil {
			return 0, nil, err
		}
		var still paasv1beta1.Volume
		switch err := s.client.Get(ctx, types.NamespacedName{Namespace: vol.Namespace, Name: vol.Name}, &still); {
		case apierrors.IsNotFound(err):
		case err != nil:
			return 0, nil, fmt.Errorf("application: get volume %s: %w", vol.Name, err)
		default:
			remaining++
		}
	}
	return remaining, refusals, nil
}

// joinRefusals reports a failure first (it can be retried), then the refusals as one TaskRefusal.
func joinRefusals(refusals []string, err error) error {
	if err != nil {
		return err
	}
	if len(refusals) == 0 {
		return nil
	}
	return &svcoperator.TaskRefusal{Reason: strings.Join(refusals, "; ")}
}
