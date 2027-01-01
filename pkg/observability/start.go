package observability

import (
	"context"
	"log/slog"
	"time"
)

// Start is Init plus the deferred-flush boilerplate every long-running cmd/*
// repeated: it returns a stop func to defer, which flushes the exporters on a
// context detached from ctx (ctx is already cancelled when a signal ended the
// run, and the exporters would give up at once on it, losing the final flush)
// bounded by flushTimeout. A failed flush is logged to logger, not returned.
func Start(ctx context.Context, logger *slog.Logger, cfg Config, flushTimeout time.Duration) (stop func(), err error) {
	shutdown, err := Init(ctx, cfg)
	if err != nil {
		return nil, err
	}
	return func() {
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
		defer cancel()
		if err := shutdown(flushCtx); err != nil {
			logger.ErrorContext(ctx, cfg.ServiceName+": observability shutdown", "error", err)
		}
	}, nil
}
