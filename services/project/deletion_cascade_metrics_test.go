package project_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/services/project"
)

// gaugeValue returns the single data point of the named gauge, or ok=false when it was never
// recorded.
func gaugeValue(t *testing.T, reader *sdkmetric.ManualReader, name string) (float64, bool) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != name {
				continue
			}
			switch d := m.Data.(type) {
			case metricdata.Gauge[int64]:
				return float64(d.DataPoints[0].Value), true
			case metricdata.Gauge[float64]:
				return d.DataPoints[0].Value, true
			}
		}
	}
	return 0, false
}

func newMeteredCascade(t *testing.T, f *cascadeFixture, reg fakeRegistry) *sdkmetric.ManualReader {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	now := func() time.Time { return *f.clock }
	f.cascade = project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects: f.projects, Tasks: f.tasks, Registry: reg,
		Enablements: newMemEnablementRepo("application", "build"),
		Deleter:     f.deleter, Events: f.events, Locker: noLocker{}, Now: now,
		Meter: provider.Meter("test"),
	})
	return reader
}

func TestDeletionCascade_ReportsFailedTasksOfDeletingProjects(t *testing.T) {
	// Arrange: build keeps failing until its attempts run out.
	f := newCascadeFixture(t, []string{"application", "build"}, deletingProject())
	reader := newMeteredCascade(t, f, cascadeRegistry())
	f.deleter.answer["ep-build"] = project.DeletionResult{Status: project.DeletionFailed, Reason: "boom"}
	ctx := context.Background()

	// Act
	for i := 0; i < project.MaxDeletionAttempts; i++ {
		*f.clock = f.clock.Add(2 * time.Hour)
		_ = f.cascade.Tick(ctx)
	}

	// Assert
	got, ok := gaugeValue(t, reader, "minerva.project.deletion.failed_tasks")
	require.True(t, ok, "failed_tasks gauge was never recorded")
	require.Equal(t, 1.0, got)
}

func TestDeletionCascade_ReportsZeroFailedTasksWhenNothingIsDeleting(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, nil)
	reader := newMeteredCascade(t, f, cascadeRegistry())

	// Act
	require.NoError(t, f.cascade.Tick(context.Background()))

	// Assert: a recorded 0 (not an absent series) lets the alert tell "healthy" from "not reporting".
	got, ok := gaugeValue(t, reader, "minerva.project.deletion.failed_tasks")
	require.True(t, ok)
	require.Equal(t, 0.0, got)
	age, ok := gaugeValue(t, reader, "minerva.project.deletion.oldest_in_progress_seconds")
	require.True(t, ok)
	require.Equal(t, 0.0, age)
}

func TestDeletionCascade_ReportsHowLongTheOldestTaskHasBeenInProgress(t *testing.T) {
	// Arrange
	f := newCascadeFixture(t, []string{"application", "build"}, deletingProject())
	reader := newMeteredCascade(t, f, cascadeRegistry())
	f.deleter.answer["ep-build"] = project.DeletionResult{Status: project.DeletionInProgress}
	ctx := context.Background()
	_ = f.cascade.Tick(ctx)

	// Act
	*f.clock = f.clock.Add(90 * time.Minute)
	_ = f.cascade.Tick(ctx)

	// Assert
	age, ok := gaugeValue(t, reader, "minerva.project.deletion.oldest_in_progress_seconds")
	require.True(t, ok)
	require.InDelta(t, (90 * time.Minute).Seconds(), age, 1)
}
