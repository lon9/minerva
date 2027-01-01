package trigger

import (
	"context"
	"log/slog"
	"time"
)

// Syncer is what SyncLoop drives; *Manager implements it.
type Syncer interface {
	Sync(desired []Spec)
}

// ListFunc returns the triggers that should be running now.
type ListFunc func(ctx context.Context) ([]Spec, error)

// SyncLoop syncs once, then again on every receive from events (a Function
// changed) and every resync interval as a safety net for a missed event. It
// returns when ctx is done. A failed list keeps the running set: an API blip
// must not stop every trigger. logger may be nil.
func SyncLoop(ctx context.Context, list ListFunc, syncer Syncer, events <-chan struct{}, resync time.Duration, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	ticker := time.NewTicker(resync)
	defer ticker.Stop()
	for {
		specs, err := list(ctx)
		if err != nil {
			logger.WarnContext(ctx, "function-trigger-dispatcher: listing triggers failed, keeping the current set", "error", err)
		} else {
			syncer.Sync(specs)
		}
		select {
		case <-ctx.Done():
			return
		case <-events:
		case <-ticker.C:
		}
	}
}
