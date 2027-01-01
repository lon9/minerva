package routing

import (
	"context"
	"errors"
	"fmt"
)

// PurgeTask removes the domains taskID owns, the way DeleteCustomDomain does
// (ADR-0157). It runs before the Task's Environments are deleted, so the route
// can still be taken out of the cluster.
func (s *Service) PurgeTask(ctx context.Context, projectID, taskID string) (int, error) {
	owned, err := s.Store.ListByTask(ctx, projectID, taskID)
	if err != nil {
		return 0, fmt.Errorf("routing: list task domains: %w", err)
	}
	for _, d := range owned {
		if _, err := s.DeleteCustomDomain(ctx, projectID, d.ID); err != nil && !errors.Is(err, ErrDomainNotFound) {
			return 0, fmt.Errorf("routing: delete task domain %s: %w", d.ID, err)
		}
	}
	return 0, nil
}
