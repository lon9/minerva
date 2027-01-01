package main

import (
	"context"

	"go.opentelemetry.io/otel/metric"
)

// newCleanupLeakedHook returns the BuildReconciler.OnCleanupLeaked callback. It counts Builds
// whose finalizer was dropped after the cleanup timeout; the Prometheus exporter exposes it as
// paas_build_cleanup_leaked_total.
func newCleanupLeakedHook(meter metric.Meter) (func(), error) {
	leaked, err := meter.Int64Counter(
		"paas_build_cleanup_leaked",
		metric.WithDescription("Builds whose registry tag cleanup timed out and was abandoned"),
	)
	if err != nil {
		return nil, err
	}
	return func() { leaked.Add(context.Background(), 1) }, nil
}
