package platformevents

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/recorderlife"
)

func lifecycleSpec(service string) recorderlife.Spec {
	return recorderlife.Spec{Service: service, Noun: "notification publishing", Client: "notification client", AddrKey: "worker"}
}

// AnnouncePublishing logs whether notification publishing is on for service.
// envVar names the address variable and consequence what goes unpublished.
func AnnouncePublishing(ctx context.Context, logger *slog.Logger, service, workerAddr, sourceService, envVar, consequence string) {
	recorderlife.Announce(ctx, logger, lifecycleSpec(service), workerAddr, sourceService, envVar, consequence)
}

// ShutdownOnExit flushes the client returned by Connect within
// recorderlife.ShutdownTimeout and logs a failure. Defer it.
func ShutdownOnExit(ctx context.Context, logger *slog.Logger, service string, shutdown func(context.Context) error) {
	recorderlife.ShutdownOnExit(ctx, logger, lifecycleSpec(service), shutdown)
}
