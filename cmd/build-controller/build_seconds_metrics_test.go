package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestBuildSecondsHook_AccumulatesSecondsPerProject(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	hook, err := newBuildSecondsHook(meter)
	require.NoError(t, err)

	// Act
	hook("proj-a", 90)
	hook("proj-a", 30.5)
	hook("proj-b", 10)

	// Assert
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	got := map[string]float64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "paas_build_seconds" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[float64]).DataPoints {
				id, _ := dp.Attributes.Value(attribute.Key("project_id"))
				got[id.AsString()] = dp.Value
			}
		}
	}
	require.Equal(t, map[string]float64{"proj-a": 120.5, "proj-b": 10}, got)
}
