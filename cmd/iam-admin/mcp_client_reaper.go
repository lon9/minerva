package main

import (
	"context"
	"log/slog"
	"time"
)

// mcpClientSweepInterval is how often expired MCP clients are looked for.
const mcpClientSweepInterval = time.Hour

// mcpClientReaper removes the MCP clients nobody consented to and those gone
// unused (ADR-0165).
type mcpClientReaper interface {
	ReapExpired(ctx context.Context, now time.Time) (int, error)
}

// runMCPClientReaper sweeps now and then every interval until ctx ends. Every
// replica runs it: removing a client twice is harmless.
func runMCPClientReaper(ctx context.Context, logger *slog.Logger, reaper mcpClientReaper, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		n, err := reaper.ReapExpired(ctx, time.Now())
		if err != nil && ctx.Err() == nil {
			logger.Error("iam-admin: remove expired mcp clients", "error", err)
		}
		if n > 0 {
			logger.Info("iam-admin: removed expired mcp clients", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
