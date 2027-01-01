package auditlog

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/recorderlife"
)

func lifecycleSpec(service string) recorderlife.Spec {
	return recorderlife.Spec{Service: service, Noun: "audit recording", Client: "audit client", AddrKey: "writer"}
}

// AnnounceRecording logs whether audit recording is on for service, so an
// operator can tell a deployment without audit-writer from a misconfigured one.
// envVar names the address variable and consequence what goes unrecorded.
func AnnounceRecording(ctx context.Context, logger *slog.Logger, service, writerAddr, sourceService, envVar, consequence string) {
	recorderlife.Announce(ctx, logger, lifecycleSpec(service), writerAddr, sourceService, envVar, consequence)
}

// ShutdownOnExit flushes the client returned by Connect within
// recorderlife.ShutdownTimeout and logs a failure. Defer it.
func ShutdownOnExit(ctx context.Context, logger *slog.Logger, service string, shutdown func(context.Context) error) {
	recorderlife.ShutdownOnExit(ctx, logger, lifecycleSpec(service), shutdown)
}
