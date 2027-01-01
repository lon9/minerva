package pubsub_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/services/pubsub"
)

func TestOTelMetrics_CountsConvergencesByKindAndResult(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	m := pubsub.NewOTelMetrics(provider.Meter(pubsub.OTelMeterName))

	// Act
	m.Convergence(context.Background(), "topic", "success", time.Second)
	m.Convergence(context.Background(), "topic", "success", time.Second)
	m.Convergence(context.Background(), "account", "failure", time.Second)

	// Assert
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	totals := map[string]int64{}
	var histograms int
	for _, sm := range rm.ScopeMetrics {
		for _, mt := range sm.Metrics {
			switch d := mt.Data.(type) {
			case metricdata.Sum[int64]:
				for _, dp := range d.DataPoints {
					kind, _ := dp.Attributes.Value("kind")
					result, _ := dp.Attributes.Value("result")
					totals[kind.AsString()+"/"+result.AsString()] = dp.Value
				}
			case metricdata.Histogram[float64]:
				histograms += len(d.DataPoints)
			}
		}
	}
	require.Equal(t, map[string]int64{"topic/success": 2, "account/failure": 1}, totals)
	require.Equal(t, 2, histograms, "one duration series per kind")
}

func TestOTelMetrics_CountsDriftByKind(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	m := pubsub.NewOTelMetrics(provider.Meter(pubsub.OTelMeterName))

	// Act
	m.Drift(context.Background(), "topic")
	m.Drift(context.Background(), "topic")
	m.Drift(context.Background(), "subscription")

	// Assert
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	totals := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, mt := range sm.Metrics {
			if mt.Name != "minerva.pubsub.drift" {
				continue
			}
			for _, dp := range mt.Data.(metricdata.Sum[int64]).DataPoints {
				kind, _ := dp.Attributes.Value("kind")
				totals[kind.AsString()] = dp.Value
			}
		}
	}
	require.Equal(t, map[string]int64{"topic": 2, "subscription": 1}, totals)
}

type fakeStateCounts map[string]int

func (f fakeStateCounts) CountByState(context.Context) (map[string]int, error) { return f, nil }

func TestRegisterStateGauge_ReportsRowsPerKindAndState(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	err := pubsub.RegisterStateGauge(provider.Meter(pubsub.OTelMeterName), pubsub.StateCountSources{
		Account:      fakeStateCounts{"ACTIVE": 3},
		Topic:        fakeStateCounts{"PENDING": 1, "DELETING": 2},
		Subscription: fakeStateCounts{},
	})
	require.NoError(t, err)

	// Act
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	// Assert
	got := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, mt := range sm.Metrics {
			if g, ok := mt.Data.(metricdata.Gauge[int64]); ok {
				for _, dp := range g.DataPoints {
					kind, _ := dp.Attributes.Value("kind")
					state, _ := dp.Attributes.Value("state")
					got[kind.AsString()+"/"+state.AsString()] = dp.Value
				}
			}
		}
	}
	require.Equal(t, map[string]int64{"account/ACTIVE": 3, "topic/PENDING": 1, "topic/DELETING": 2}, got)
}

type fakeCapacity []pubsub.ServerStorage

func (f fakeCapacity) StorageCapacity(context.Context) ([]pubsub.ServerStorage, error) { return f, nil }

func TestRegisterCapacityGauge_ReportsTheReservedShareOfEachServersBudget(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	err := pubsub.RegisterCapacityGauge(provider.Meter(pubsub.OTelMeterName), fakeCapacity{
		{Server: "n0", MaxBytes: 1000, ReservedBytes: 250},
		{Server: "n1", MaxBytes: 1000, ReservedBytes: 900},
		{Server: "n2", MaxBytes: 0, ReservedBytes: 0}, // no budget reported: skipped, not divided by zero
	})
	require.NoError(t, err)

	// Act
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))

	// Assert
	got := map[string]float64{}
	for _, sm := range rm.ScopeMetrics {
		for _, mt := range sm.Metrics {
			if mt.Name != "minerva.pubsub.nats.storage.reserved_ratio" {
				continue
			}
			g, ok := mt.Data.(metricdata.Gauge[float64])
			require.True(t, ok)
			for _, dp := range g.DataPoints {
				server, _ := dp.Attributes.Value("server")
				got[server.AsString()] = dp.Value
			}
		}
	}
	require.Equal(t, map[string]float64{"n0": 0.25, "n1": 0.9}, got)
}
