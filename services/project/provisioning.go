package project

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// ProvisioningGrace is how long a Project may stay provisioning before the reconciler finishes
// it. CreateProject normally completes in seconds, so a younger row is still in flight.
const ProvisioningGrace = 2 * time.Minute

// ReconcileProvisioning finishes Projects whose CreateProject stopped between the row insert
// and the follow-up steps (REL-016): it repeats the Owner grant and the core-service
// enablement, then clears the flag. Both steps are safe to repeat. One failing Project does not
// stop the others; it stays provisioning and is retried on the next tick.
func (s *Service) ReconcileProvisioning(ctx context.Context, grace time.Duration) error {
	stuck, err := s.projects.ListProvisioning(ctx, s.now().Add(-grace))
	if err != nil {
		return fmt.Errorf("project: list provisioning projects: %w", err)
	}
	var errs []error
	for _, p := range stuck {
		if err := s.owners.GrantOwner(ctx, p.ID, p.CreatedBy); err != nil {
			errs = append(errs, fmt.Errorf("project %s: grant owner: %w", p.ID, err))
			continue
		}
		if err := s.enableCoreServices(ctx, p.ID); err != nil {
			errs = append(errs, fmt.Errorf("project %s: enable core services: %w", p.ID, err))
			continue
		}
		if err := s.projects.MarkProvisioned(ctx, p.ID); err != nil {
			errs = append(errs, fmt.Errorf("project %s: mark provisioned: %w", p.ID, err))
		}
	}
	return errors.Join(errs...)
}

// RunProvisioningReconciler calls ReconcileProvisioning every interval until ctx is cancelled.
// Failures are logged and retried on the next tick. A nil logger uses slog.Default().
func (s *Service) RunProvisioningReconciler(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.ReconcileProvisioning(ctx, ProvisioningGrace); err != nil && ctx.Err() == nil {
				logger.Error("project provisioning reconcile failed", "error", err)
			}
		}
	}
}
