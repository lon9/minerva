package admin

import (
	"context"
	"fmt"

	"github.com/lon9/minerva/pkg/projectservices"
)

// projectServicesStore is the subset of *repo.ProjectServiceEnablementRepository
// the subscriber needs.
type projectServicesStore interface {
	Apply(ctx context.Context, projectID string, services []string, version int64) error
}

// ProjectServicesService applies enabled-services events from the event bus
// (ADR-0100): it records the Project's enabled services and then invalidates
// the Project's L2 effective-permissions cache, so the next cache-miss
// computation in authz masks with the new set. It is the handler behind
// projectservices.Subscribe, and mirrors ProjectStateService (ADR-0090).
type ProjectServicesService struct {
	store projectServicesStore
	cache effectivePermissionsInvalidator
}

func NewProjectServicesService(store projectServicesStore, cache effectivePermissionsInvalidator) *ProjectServicesService {
	return &ProjectServicesService{store: store, cache: cache}
}

// Apply is idempotent: the store ignores older versions, and the cache is
// invalidated even for an equal version so that a redelivery after a failed
// invalidation still repairs the cache. Any error is returned so the bus
// redelivers the event.
func (s *ProjectServicesService) Apply(ctx context.Context, ev projectservices.Event) error {
	if err := s.store.Apply(ctx, ev.ProjectID, ev.EnabledServices, ev.Version); err != nil {
		return fmt.Errorf("admin: store enabled services of project %s: %w", ev.ProjectID, err)
	}
	if err := s.cache.InvalidateProject(ctx, ev.ProjectID); err != nil {
		return fmt.Errorf("admin: enabled services of project %s stored but invalidating its cache failed: %w", ev.ProjectID, err)
	}
	return nil
}
