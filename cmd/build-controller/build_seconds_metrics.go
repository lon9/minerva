package main

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// newBuildSecondsHook returns the BuildReconciler.OnBuildFinished callback. It adds the seconds
// each Build ran to a per-project counter; the Prometheus exporter exposes it as
// paas_build_seconds_total{project_id} (ADR-0087). project_id is one of the few allowed
// high-cardinality labels.
func newBuildSecondsHook(meter metric.Meter) (func(projectID string, seconds float64), error) {
	seconds, err := meter.Float64Counter(
		"paas_build_seconds",
		metric.WithDescription("Seconds Builds ran, by project"),
	)
	if err != nil {
		return nil, err
	}
	return func(projectID string, s float64) {
		seconds.Add(context.Background(), s, metric.WithAttributes(attribute.String("project_id", projectID)))
	}, nil
}
