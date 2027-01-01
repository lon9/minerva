package metering

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/db/meteringrepo"
)

type fakeRunLister struct {
	runs  []meteringrepo.CollectorRun
	err   error
	since time.Time
}

func (f *fakeRunLister) ListSince(_ context.Context, since time.Time) ([]meteringrepo.CollectorRun, error) {
	f.since = since
	return f.runs, f.err
}

func collectMetering(t *testing.T, setup func(p *sdkmetric.MeterProvider)) map[string]metricdata.Metrics {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	setup(provider)

	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func gaugeBySource(t *testing.T, m metricdata.Metrics) map[string]int64 {
	t.Helper()
	gauge, ok := m.Data.(metricdata.Gauge[int64])
	require.True(t, ok, "%s is %T", m.Name, m.Data)
	out := map[string]int64{}
	for _, dp := range gauge.DataPoints {
		v, _ := dp.Attributes.Value("source")
		out[v.AsString()] = dp.Value
	}
	return out
}

func TestRegisterCollectionGauges_reportsLagFailedAndGapPeriodsPerSource(t *testing.T) {
	// Arrange
	now := time.Date(2026, 10, 23, 10, 30, 0, 0, time.UTC)
	hour := func(h int) time.Time { return time.Date(2026, 10, 23, h, 0, 0, 0, time.UTC) }
	runs := &fakeRunLister{runs: []meteringrepo.CollectorRun{
		{Source: "build", PeriodStart: hour(7), Status: meteringrepo.RunOK},
		{Source: "build", PeriodStart: hour(8), Status: meteringrepo.RunFailed},
		{Source: "build", PeriodStart: hour(9), Status: meteringrepo.RunFailed},
		{Source: "compute/cluster:a", PeriodStart: hour(8), Status: meteringrepo.RunOK},
		{Source: "compute/cluster:a", PeriodStart: hour(9), Status: meteringrepo.RunGap},
		{Source: rollupDailySource, PeriodStart: time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC), Status: meteringrepo.RunOK},
	}}

	// Act
	got := collectMetering(t, func(p *sdkmetric.MeterProvider) {
		require.NoError(t, RegisterCollectionGauges(p.Meter("test"), runs, func() time.Time { return now }))
	})

	// Assert
	require.Equal(t, map[string]int64{
		"build":             int64((2*time.Hour + 30*time.Minute).Seconds()),
		"compute/cluster:a": int64((1*time.Hour + 30*time.Minute).Seconds()),
		rollupDailySource:   int64((34*time.Hour + 30*time.Minute).Seconds()),
	}, gaugeBySource(t, got["minerva.metering.collection.lag"]))
	require.Equal(t, map[string]int64{"build": 2, "compute/cluster:a": 0, rollupDailySource: 0},
		gaugeBySource(t, got["minerva.metering.collection.failed_periods"]))
	require.Equal(t, map[string]int64{"build": 0, "compute/cluster:a": 1, rollupDailySource: 0},
		gaugeBySource(t, got["minerva.metering.collection.gap_periods"]))
	require.Equal(t, now.Add(-collectorStatusWindow).Truncate(time.Hour), runs.since)
}

func TestRegisterCollectionGauges_aSourceWithoutAnOkPeriodReportsNoLag(t *testing.T) {
	now := time.Date(2026, 10, 23, 10, 30, 0, 0, time.UTC)
	runs := &fakeRunLister{runs: []meteringrepo.CollectorRun{
		{Source: "build", PeriodStart: now.Truncate(time.Hour), Status: meteringrepo.RunFailed},
	}}

	got := collectMetering(t, func(p *sdkmetric.MeterProvider) {
		require.NoError(t, RegisterCollectionGauges(p.Meter("test"), runs, func() time.Time { return now }))
	})

	// A lag of 0 would read as "caught up"; with nothing collected there is no lag to report.
	if m, ok := got["minerva.metering.collection.lag"]; ok {
		require.Empty(t, gaugeBySource(t, m))
	}
	require.Equal(t, map[string]int64{"build": 1}, gaugeBySource(t, got["minerva.metering.collection.failed_periods"]))
}

func TestRegisterCollectionGauges_aFailingStoreReportsNothingInsteadOfZeros(t *testing.T) {
	runs := &fakeRunLister{err: errors.New("db down")}

	got := collectMetering(t, func(p *sdkmetric.MeterProvider) {
		require.NoError(t, RegisterCollectionGauges(p.Meter("test"), runs, time.Now))
	})

	for _, name := range []string{"lag", "failed_periods", "gap_periods"} {
		if m, ok := got["minerva.metering.collection."+name]; ok {
			require.Empty(t, gaugeBySource(t, m), "a failed read must not look like a healthy source (%s)", name)
		}
	}
}
