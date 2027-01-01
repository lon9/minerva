// Command function-invoker makes one scheduled HTTP call to a Function
// (ADR-0110). The Orchestrator runs it from a CronJob; it exits non-zero unless
// the Function answers 2xx, so the Job's history records the outcome.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/services/function/invoker"
)

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("function-invoker: failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := invoker.ConfigFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if err := invoker.Run(ctx, cfg, nil); err != nil {
		return err
	}
	logger.Info("function-invoker: call succeeded", "url", cfg.URL, "method", cfg.Method)
	return nil
}
