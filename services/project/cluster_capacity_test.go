package project_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/services/project"
)

// capacityCluster is a cluster with the default lines. verified records a check
// that matches its connection fields.
func capacityCluster(id string, state projectrepo.ClusterState, verified bool) projectrepo.Cluster {
	c := projectrepo.Cluster{
		ID: id, Arch: "amd64", State: state,
		PlacementUnits: 40000, CapacityUnits: 50000,
		FunctionPlacement: 2400, FunctionCapacity: 3000,
	}
	if verified {
		c.VerifiedFingerprint = c.ConnectionFingerprint()
	}
	return c
}

func TestPlaceableCapacity(t *testing.T) {
	staleCheck := capacityCluster("stale", projectrepo.ClusterStandby, false)
	staleCheck.VerifiedFingerprint = "recorded-before-the-endpoints-changed"

	tests := []struct {
		name     string
		clusters []projectrepo.Cluster
		reserved map[string]projectrepo.ClusterUsage
		want     project.PlaceableCapacity
	}{
		{
			name:     "an ACTIVE cluster offers what is left below its placement lines",
			clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true)},
			reserved: map[string]projectrepo.ClusterUsage{"a": {Units: 30000, Functions: 400}},
			want:     project.PlaceableCapacity{ActiveUnits: 10000, ActiveFunctions: 2000},
		},
		{
			name:     "a cluster past a placement line does not count below zero",
			clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true)},
			reserved: map[string]projectrepo.ClusterUsage{"a": {Units: 45000, Functions: 2500}},
			want:     project.PlaceableCapacity{},
		},
		{
			name:     "a cluster full of Functions takes no new Project, so its units do not count",
			clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true)},
			reserved: map[string]projectrepo.ClusterUsage{"a": {Units: 10000, Functions: 2400}},
			want:     project.PlaceableCapacity{},
		},
		{
			name:     "a cluster full of units takes no new Project, so its Functions do not count",
			clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true)},
			reserved: map[string]projectrepo.ClusterUsage{"a": {Units: 40000, Functions: 100}},
			want:     project.PlaceableCapacity{},
		},
		{
			name: "only a STANDBY cluster with a current check is a spare",
			clusters: []projectrepo.Cluster{
				capacityCluster("verified", projectrepo.ClusterStandby, true),
				capacityCluster("unverified", projectrepo.ClusterStandby, false),
				staleCheck,
			},
			want: project.PlaceableCapacity{StandbyUnits: 40000, StandbyFunctions: 2400},
		},
		{
			name:     "a DRAINING cluster offers nothing",
			clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterDraining, true)},
			want:     project.PlaceableCapacity{},
		},
		{
			name: "the remainders of several clusters add up",
			clusters: []projectrepo.Cluster{
				capacityCluster("a", projectrepo.ClusterActive, true),
				capacityCluster("b", projectrepo.ClusterActive, true),
			},
			reserved: map[string]projectrepo.ClusterUsage{"a": {Units: 39000}},
			want:     project.PlaceableCapacity{ActiveUnits: 41000, ActiveFunctions: 4800},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Act
			got := project.ComputePlaceableCapacity(tt.clusters, tt.reserved)

			// Assert
			if got != tt.want {
				t.Errorf("ComputePlaceableCapacity = %+v, want %+v", got, tt.want)
			}
		})
	}
}

type fakeCapacitySource struct {
	clusters []projectrepo.Cluster
	reserved map[string]projectrepo.ClusterUsage
	listErr  error
	usageErr error
}

func (f fakeCapacitySource) List(context.Context) ([]projectrepo.Cluster, error) {
	return f.clusters, f.listErr
}

func (f fakeCapacitySource) ReservedUsage(context.Context) (map[string]projectrepo.ClusterUsage, error) {
	return f.reserved, f.usageErr
}

// collectInt64Gauges returns every int64 gauge point as "name{k=v,...}" (the
// attributes in key order) -> value.
func collectInt64Gauges(t *testing.T, reader *sdkmetric.ManualReader) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	// A failing callback reports its error here; the assertions look at what was
	// observed, so it is not fatal.
	_ = reader.Collect(context.Background(), &rm)
	got := map[string]int64{}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			gauge, ok := m.Data.(metricdata.Gauge[int64])
			if !ok {
				continue
			}
			for _, p := range gauge.DataPoints {
				got[m.Name+"{"+p.Attributes.Encoded(attribute.DefaultEncoder())+"}"] = p.Value
			}
		}
	}
	return got
}

func registerCapacityGauges(t *testing.T, src fakeCapacitySource, settings project.CapacitySettings) *sdkmetric.ManualReader {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	if err := project.RegisterClusterCapacityGauges(provider.Meter("test"), src, settings); err != nil {
		t.Fatalf("RegisterClusterCapacityGauges: %v", err)
	}
	return reader
}

func TestClusterCapacityGaugesReportEachClusterTheRemaindersAndTheSettings(t *testing.T) {
	// Arrange
	reader := registerCapacityGauges(t, fakeCapacitySource{
		clusters: []projectrepo.Cluster{
			capacityCluster("a", projectrepo.ClusterActive, true),
			capacityCluster("b", projectrepo.ClusterStandby, true),
		},
		reserved: map[string]projectrepo.ClusterUsage{"a": {Units: 1000, Functions: 40}},
	}, project.CapacitySettings{
		StandbyTarget: 1, StandbyLeadDays: 7, HardwareLeadDays: 60, MarginDays: 8,
		MinRemainingUnits: 8000, MinRemainingFunctions: 480,
		AutoActivate: true, ActivateBelow: project.AutoActivationThresholds{Units: 9000, Functions: 500},
	})

	// Act
	got := collectInt64Gauges(t, reader)

	// Assert
	want := map[string]int64{
		"minerva.project.cluster.reserved_units{cluster=a}":                       1000,
		"minerva.project.cluster.reserved_functions{cluster=a}":                   40,
		"minerva.project.cluster.placement_units{cluster=a}":                      40000,
		"minerva.project.cluster.capacity_units{cluster=a}":                       50000,
		"minerva.project.cluster.function_placement{cluster=a}":                   2400,
		"minerva.project.cluster.function_capacity{cluster=a}":                    3000,
		"minerva.project.cluster.reserved_units{cluster=b}":                       0,
		"minerva.project.cluster.reserved_functions{cluster=b}":                   0,
		"minerva.project.clusters{state=ACTIVE,verified=true}":                    1,
		"minerva.project.clusters{state=STANDBY,verified=true}":                   1,
		"minerva.project.clusters{state=STANDBY,verified=false}":                  0,
		"minerva.project.clusters{state=DRAINING,verified=true}":                  0,
		"minerva.project.capacity.placeable{dimension=units,source=active}":       39000,
		"minerva.project.capacity.placeable{dimension=units,source=standby}":      40000,
		"minerva.project.capacity.placeable{dimension=functions,source=active}":   2360,
		"minerva.project.capacity.placeable{dimension=functions,source=standby}":  2400,
		"minerva.project.capacity.setting{setting=standby_target}":                1,
		"minerva.project.capacity.setting{setting=standby_lead_days}":             7,
		"minerva.project.capacity.setting{setting=hardware_lead_days}":            60,
		"minerva.project.capacity.setting{setting=margin_days}":                   8,
		"minerva.project.capacity.setting{setting=min_remaining_units}":           8000,
		"minerva.project.capacity.setting{setting=min_remaining_functions}":       480,
		"minerva.project.capacity.setting{setting=auto_activate}":                 1,
		"minerva.project.capacity.setting{setting=auto_activate_below_units}":     9000,
		"minerva.project.capacity.setting{setting=auto_activate_below_functions}": 500,
	}
	for series, value := range want {
		if v, ok := got[series]; !ok || v != value {
			t.Errorf("%s = %d (reported %v), want %d", series, v, ok, value)
		}
	}
}

// The alert that announces an automatic switch reads when it happened, so a
// restarted or second replica reports it too. A cluster never activated that
// way has no series.
func TestClusterCapacityGaugesReportWhenAClusterWasActivatedAutomatically(t *testing.T) {
	switched := capacityCluster("b", projectrepo.ClusterActive, true)
	switched.AutoActivatedAt = time.Unix(1_800_000_000, 0)
	reader := registerCapacityGauges(t, fakeCapacitySource{
		clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true), switched},
	}, project.CapacitySettings{})

	got := collectInt64Gauges(t, reader)

	if v := got["minerva.project.cluster.auto_activated_timestamp{cluster=b}"]; v != 1_800_000_000 {
		t.Errorf("b = %d, want 1800000000", v)
	}
	if v, ok := got["minerva.project.cluster.auto_activated_timestamp{cluster=a}"]; ok {
		t.Errorf("a = %d, want no series", v)
	}
	if v, ok := got["minerva.project.capacity.setting{setting=auto_activate}"]; !ok || v != 0 {
		t.Errorf("auto_activate = %d (reported %v), want a reported 0", v, ok)
	}
}

// A zero standby target is a real setting, not an unset one.
func TestClusterCapacityGaugesReportZeroSettings(t *testing.T) {
	reader := registerCapacityGauges(t, fakeCapacitySource{}, project.CapacitySettings{})

	got := collectInt64Gauges(t, reader)

	if v, ok := got["minerva.project.capacity.setting{setting=standby_target}"]; !ok || v != 0 {
		t.Errorf("standby_target = %d (reported %v), want a reported 0", v, ok)
	}
}

// A database that cannot be read must leave the series absent, so the "cannot
// judge" alert fires. Zeros would read as "no capacity left".
func TestClusterCapacityGaugesReportNothingWhenTheDatabaseCannotBeRead(t *testing.T) {
	down := errors.New("database is down")
	for name, src := range map[string]fakeCapacitySource{
		"clusters": {listErr: down},
		"reserved": {clusters: []projectrepo.Cluster{capacityCluster("a", projectrepo.ClusterActive, true)}, usageErr: down},
	} {
		t.Run(name, func(t *testing.T) {
			reader := registerCapacityGauges(t, src, project.CapacitySettings{StandbyTarget: 1})

			got := collectInt64Gauges(t, reader)

			if len(got) != 0 {
				t.Errorf("reported %v, want nothing", got)
			}
		})
	}
}
