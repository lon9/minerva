package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/projectstate"
)

// projectStateStore is the subset of *repo.ProjectStateRepository the
// subscriber needs.
type projectStateStore interface {
	Apply(ctx context.Context, projectID, state string, version int64) error
}

// ProjectStateService applies Project lifecycle state events from the event
// bus (ADR-0090): it records the state and then invalidates the Project's L2
// effective-permissions cache, so the next cache-miss computation in authz
// sees the new state. It is the handler behind projectstate.Subscribe.
type ProjectStateService struct {
	store projectStateStore
	cache effectivePermissionsInvalidator
}

func NewProjectStateService(store projectStateStore, cache effectivePermissionsInvalidator) *ProjectStateService {
	return &ProjectStateService{store: store, cache: cache}
}

// Apply is idempotent: the store ignores older versions, and the cache is
// invalidated even for an equal version so that a redelivery after a failed
// invalidation still repairs the cache. Any error is returned so the bus
// redelivers the event.
func (s *ProjectStateService) Apply(ctx context.Context, ev projectstate.Event) error {
	if err := s.store.Apply(ctx, ev.ProjectID, string(ev.State), ev.Version); err != nil {
		return fmt.Errorf("admin: store state of project %s: %w", ev.ProjectID, err)
	}
	if err := s.cache.InvalidateProject(ctx, ev.ProjectID); err != nil {
		return fmt.Errorf("admin: state of project %s stored but invalidating its cache failed: %w", ev.ProjectID, err)
	}
	return nil
}
