package observability

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// authzMeterName is the instrumentation scope for both authz custom
// metrics below (design doc 8章). services/iam/authz and
// services/iam/nodeagent both call through this package rather than
// creating their own instruments, so the metric name and attribute keys
// cannot drift between the two.
const authzMeterName = "github.com/lon9/minerva/pkg/observability"

// Tier values for minerva.authz.check.duration's "tier" attribute: which
// cache tier answered the check (design doc 5, 8章).
const (
	TierL1 = "l1" // Node Agent in-memory cache
	TierL2 = "l2" // Valkey
	TierL3 = "l3" // Postgres (source of truth)
)

// Backend values for minerva.authz.client.backend's "backend" attribute:
// which connection pkg/authz.Dial ended up using (ADR-0012).
const (
	BackendUDS      = "uds"
	BackendFallback = "fallback"
)

// authzCheckDuration/authzClientBackend are created eagerly at package
// load time (not lazily on first use) so that otel.Meter below observes
// the SDK's default global MeterProvider before any real one has been
// installed. That is what makes these instruments the deferred/delegating
// kind (go.opentelemetry.io/otel/internal/global): every later
// otel.SetMeterProvider call - including a second one, as happens across
// sequential tests in this package - re-targets them to the new provider.
// A lazy sync.Once-style init would instead bind to whichever concrete
// provider happened to be installed at first call, and stay pinned to it.
var authzCheckDuration = newAuthzCheckDurationHistogram()

func newAuthzCheckDurationHistogram() metric.Float64Histogram {
	h, err := otel.Meter(authzMeterName).Float64Histogram(
		"minerva.authz.check.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Authorization check latency by which cache tier answered (l1/l2/l3) and whether the result was allowed"),
	)
	if err != nil {
		panic(fmt.Sprintf("observability: create minerva.authz.check.duration histogram: %v", err))
	}
	return h
}

// RecordAuthzCheckDuration records one authorization-check latency sample
// against minerva.authz.check.duration (design doc 8章). tier identifies
// which cache tier answered (TierL1/TierL2/TierL3); allowed is the check's
// outcome.
func RecordAuthzCheckDuration(ctx context.Context, tier string, allowed bool, d time.Duration) {
	authzCheckDuration.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("tier", tier),
		attribute.Bool("allowed", allowed),
	))
}

var authzClientBackend = newAuthzClientBackendCounter()

func newAuthzClientBackendCounter() metric.Int64Counter {
	c, err := otel.Meter(authzMeterName).Int64Counter(
		"minerva.authz.client.backend",
		metric.WithDescription("Count of pkg/authz.Dial connections by which backend answered (uds vs fallback), ADR-0012"),
	)
	if err != nil {
		panic(fmt.Sprintf("observability: create minerva.authz.client.backend counter: %v", err))
	}
	return c
}

// RecordAuthzClientBackend increments minerva.authz.client.backend
// (design doc 8章) each time pkg/authz.Dial resolves which backend it will
// use: BackendUDS (the primary, same-node Node Agent) or BackendFallback
// (IAM Authz's direct cluster address, ADR-0012).
func RecordAuthzClientBackend(ctx context.Context, backend string) {
	authzClientBackend.Add(ctx, 1, metric.WithAttributes(attribute.String("backend", backend)))
}
