package secret

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/secretrepo"
)

// PurgeTask deletes the secrets taskID owns, the way Delete does: they can be
// restored during the grace period, so nothing is left to wait for (ADR-0157).
func (s *Service) PurgeTask(ctx context.Context, projectID, taskID string) (int, error) {
	project, err := canonicalProject(projectID)
	if err != nil {
		return 0, err
	}
	owned, err := s.store.ListByTask(ctx, project, taskID)
	if err != nil {
		return 0, fmt.Errorf("secret: list task secrets: %w", err)
	}
	for _, out := range owned {
		if _, err := s.store.SoftDelete(ctx, project, out.ID); err != nil && !errors.Is(err, secretrepo.ErrNotFound) {
			return 0, fmt.Errorf("secret: delete task secret %s: %w", out.ID, err)
		}
	}
	return 0, nil
}
