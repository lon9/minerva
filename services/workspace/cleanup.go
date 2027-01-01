package workspace

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
)

// DeleteProjectWorkspaces deletes the project's workspaces on the cluster of ctx, which the caller
// chooses, and returns how many it found, those still terminating included, so the caller polls
// until a pass finds none.
func (s *Service) DeleteProjectWorkspaces(ctx context.Context, projectID string) (int, error) {
	if projectID == "" {
		return 0, invalidArgument("project_id must not be empty")
	}
	return s.deleteWorkspaces(ctx, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID})
}

// DeleteEnvironmentWorkspaces deletes the workspaces of an Environment that is being deleted
// (ADR-0068). An Environment without a CRD has nothing to delete.
func (s *Service) DeleteEnvironmentWorkspaces(ctx context.Context, projectID, environmentID string) error {
	if projectID == "" || environmentID == "" {
		return invalidArgument("project_id and environment_id must not be empty")
	}
	_, err := s.envs.Existing(ctx, projectID, environmentID)
	if errors.Is(err, envensure.ErrCRDMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.deleteWorkspaces(ctx, client.InNamespace(paasv1beta1.NamespaceName(environmentID)))
	return err
}

func (s *Service) deleteWorkspaces(ctx context.Context, selector client.ListOption) (int, error) {
	var list paasv1beta1.WorkspaceList
	if err := s.client.List(ctx, &list, selector); err != nil {
		return 0, fmt.Errorf("workspace: list workspaces: %w", err)
	}
	for i := range list.Items {
		ws := &list.Items[i]
		if !ws.DeletionTimestamp.IsZero() {
			continue
		}
		if err := s.client.Delete(ctx, ws); err != nil && !apierrors.IsNotFound(err) {
			return 0, fmt.Errorf("workspace: delete workspace %s: %w", ws.Name, err)
		}
	}
	return len(list.Items), nil
}
