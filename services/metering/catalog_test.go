package metering

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/meteringrepo"
)

func TestCatalog_EveryMeterBelongsToExactlyOneKnownSource(t *testing.T) {
	// Arrange
	known := map[string]bool{}
	for _, s := range Sources() {
		known[s.Name] = true
	}

	// Act / Assert
	seen := map[string]bool{}
	for _, m := range Meters() {
		require.True(t, known[m.Source], "meter %s names unknown source %s", m.Name, m.Source)
		require.False(t, seen[m.Name], "meter %s defined twice", m.Name)
		require.NotEmpty(t, m.Unit)
		seen[m.Name] = true
	}
	for _, name := range []string{"compute_cpu", "compute_memory", "build", "registry_storage", "object_storage", "database_storage", "volume_storage"} {
		require.True(t, seen[name], "meter %s is missing", name)
	}
}

func TestCatalog_IntervalSourcesYieldCollectorConfigsWithTheirMetersAndUnits(t *testing.T) {
	// Act
	build, ok := CollectorConfigFor("build", 0)
	compute, computeOK := CollectorConfigFor("workloadobs", 0)
	_, snapshotOK := CollectorConfigFor("registry", 0)

	// Assert
	require.True(t, ok)
	require.Equal(t, []string{"build"}, build.Meters)
	require.Equal(t, map[string]string{"build": "seconds"}, build.Units)
	require.True(t, computeOK)
	require.ElementsMatch(t, []string{"compute_cpu", "compute_memory"}, compute.Meters)
	require.Equal(t, "core_seconds", compute.Units["compute_cpu"])
	require.Equal(t, "byte_seconds", compute.Units["compute_memory"])
	require.False(t, snapshotOK, "a snapshot source has no collector")
}

func TestCatalog_SnapshotSourcesYieldSamplerConfigsWithTheirServiceAndMeasurePeriod(t *testing.T) {
	// Arrange
	cases := []struct {
		source, meter, service string
		period                 time.Duration
	}{
		{"registry", "registry_storage", "registry", 15 * time.Minute},
		{"storage", "object_storage", "storage", 15 * time.Minute},
		{"database", "database_storage", "database", SamplePeriod},
		{"application", "volume_storage", "application", SamplePeriod},
	}
	for _, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			// Act
			cfg, ok := SamplerConfigFor(tc.source, 0)

			// Assert
			require.True(t, ok)
			require.Equal(t, tc.source, cfg.Source)
			require.Equal(t, []SnapshotMeter{{Name: tc.meter, Service: tc.service, Unit: "byte_seconds"}}, cfg.Meters)
			require.Equal(t, tc.period, cfg.MeasurePeriod)
		})
	}
	_, ok := SamplerConfigFor("build", 0)
	require.False(t, ok, "an interval source has no sampler")
}

type declaringSource struct {
	fakeIntervalSource
	declared map[string]MeterKind
	err      error
}

func (d *declaringSource) SupportedMeters(context.Context) (map[string]MeterKind, error) {
	return d.declared, d.err
}

func TestVerifySource_AcceptsASourceThatDeclaresItsMetersWithTheRightKind(t *testing.T) {
	// Arrange
	src := &declaringSource{declared: map[string]MeterKind{"compute_cpu": MeterInterval, "compute_memory": MeterInterval, "extra": MeterSnapshot}}

	// Act
	err := VerifySource(context.Background(), "workloadobs", src)

	// Assert
	require.NoError(t, err)
}

func TestVerifySource_RejectsMissingMetersWrongKindsAndUnknownSources(t *testing.T) {
	// Arrange
	missing := &declaringSource{declared: map[string]MeterKind{"compute_cpu": MeterInterval}}
	wrongKind := &declaringSource{declared: map[string]MeterKind{"registry_storage": MeterInterval}}
	unreachable := &declaringSource{err: errors.New("connection refused")}

	// Act / Assert
	require.ErrorContains(t, VerifySource(context.Background(), "workloadobs", missing), "compute_memory")
	require.ErrorContains(t, VerifySource(context.Background(), "registry", wrongKind), "registry_storage")
	require.ErrorContains(t, VerifySource(context.Background(), "registry", unreachable), "connection refused")
	require.ErrorContains(t, VerifySource(context.Background(), "nope", missing), "unknown source")
}

func TestCollectHour_RejectsAValueWhoseUnitIsNotTheCatalogsAndWritesNothing(t *testing.T) {
	// Arrange: the source silently changed core_seconds to core-hours
	f := newFixture()
	v := usage("p1", "compute_cpu", 1)
	v.Unit = "core_hours"
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{v}}
	c := NewCollector(CollectorConfig{Source: testSource, Meters: testMeters, LateWindow: lateWindow,
		Units: map[string]string{"compute_cpu": "core_seconds"}}, f.source, f.store, f.runs, f.orgs)

	// Act
	err := c.CollectHour(context.Background(), base, base.Add(time.Hour+time.Minute))

	// Assert
	require.ErrorIs(t, err, ErrUnexpectedSourceResponse)
	require.Empty(t, f.store.rows)
	require.Equal(t, meteringrepo.RunFailed, f.runs.runs[base].Status)
}
