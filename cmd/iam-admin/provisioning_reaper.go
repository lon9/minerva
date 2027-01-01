package main

import (
	"context"
	"log/slog"
	"time"
)

const (
	// provisioningGrace is how long a ServiceAccount may stay flagged as
	// provisioning before it counts as abandoned. A create takes seconds; ten
	// minutes leaves room for a slow Hydra without reaping a live request.
	provisioningGrace = 10 * time.Minute
	// provisioningSweepInterval is how often abandoned accounts are looked for.
	provisioningSweepInterval = time.Minute
)

// provisioningReaper removes ServiceAccounts (and their Hydra clients) whose
// creation was cut short by a process stop (IMP-28).
type provisioningReaper interface {
	ReapStaleProvisioning(ctx context.Context, now time.Time, grace time.Duration) (int, error)
}

// runProvisioningReaper sweeps until ctx ends. Every replica runs it: a sweep is
// idempotent, so two replicas reaping the same account is harmless.
func runProvisioningReaper(ctx context.Context, logger *slog.Logger, reaper provisioningReaper, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n, err := reaper.ReapStaleProvisioning(ctx, time.Now(), provisioningGrace)
			if err != nil {
				logger.Error("iam-admin: reap abandoned service accounts", "error", err)
			}
			if n > 0 {
				logger.Info("iam-admin: removed abandoned service accounts", "count", n)
			}
		}
	}
}
