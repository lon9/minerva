package pubsub

import (
	"context"
	"time"
)

// Results reported by Metrics.Convergence. They are a closed set so they are
// safe metric attribute values.
const (
	resultSuccess = "success"
	resultFailure = "failure"
)

// Metrics is what the Converger reports (pubsub-service-design.md 7). The
// production implementation is OTel-backed (NewOTelMetrics); tests use a fake.
// The Converger calls it from several goroutines at once.
type Metrics interface {
	// Convergence records one row's convergence attempt: kind is "account",
	// "topic" or "subscription", result "success" or "failure", and elapsed
	// how long the attempt took.
	Convergence(ctx context.Context, kind, result string, elapsed time.Duration)
	// Drift records that an already ACTIVE "topic" or "subscription" had to be
	// repaired in NATS (its Stream or Consumer was missing or edited).
	Drift(ctx context.Context, kind string)
}

// nopMetrics discards everything. It is the default when no Metrics is given.
type nopMetrics struct{}

func (nopMetrics) Convergence(context.Context, string, string, time.Duration) {}
func (nopMetrics) Drift(context.Context, string)                              {}
