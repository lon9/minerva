// Package recorderlife holds the process-lifecycle boilerplate every service
// repeats around an auditlog/platformevents client: announcing at startup
// whether it is on, and a bounded, logged final flush on exit.
package recorderlife

import (
	"context"
	"log/slog"
	"time"
)

// ShutdownTimeout bounds the final flush of queued events on exit. An
// unreachable receiver must not hold the process open indefinitely: what is
// still queued after this is lost, and counted, by the client.
const ShutdownTimeout = 10 * time.Second

// Spec names one recorder in log lines. The wording of the emitted lines is
// part of what operators grep for, so each field is a fixed fragment.
type Spec struct {
	// Service is the log prefix, e.g. "build-admin".
	Service string
	// Noun is what is switched on or off, e.g. "audit recording".
	Noun string
	// Client is what is shut down, e.g. "audit client".
	Client string
	// AddrKey is the log attribute key for the receiver address, e.g. "writer".
	AddrKey string
}

// Announce logs whether the recorder is on. addr is the receiver address
// (empty means off); envVar names the variable that sets it and consequence
// says what is not recorded while it is unset.
func Announce(ctx context.Context, logger *slog.Logger, s Spec, addr, sourceService, envVar, consequence string) {
	if addr == "" {
		logger.InfoContext(ctx, s.Service+": "+s.Noun+" is off ("+envVar+" is unset); "+consequence)
		return
	}
	logger.InfoContext(ctx, s.Service+": "+s.Noun+" is on", s.AddrKey, addr, "source_service", sourceService)
}

// ShutdownOnExit runs shutdown with a ShutdownTimeout deadline and logs a
// failure. It is meant to be deferred. ctx is typically already cancelled when
// the process is stopping, so the deadline is derived from a context that
// keeps ctx's values but not its cancellation.
func ShutdownOnExit(ctx context.Context, logger *slog.Logger, s Spec, shutdown func(context.Context) error) {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()
	if err := shutdown(shutdownCtx); err != nil {
		logger.ErrorContext(ctx, s.Service+": "+s.Client+" shutdown; queued events may be lost", "error", err)
	}
}
