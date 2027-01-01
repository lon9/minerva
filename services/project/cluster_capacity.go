package project

import (
	"context"
	"errors"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/lon9/minerva/db/projectrepo"
)

// The capacity metrics (ADR-0146, docs/design/cluster-autoscaling-design.md 5.2).
// deploy/helm/prometheus/rules/cluster-capacity-alerts.yml reads them under
// their exported names (dots become underscores). Every project-admin replica
// reports the same values, so a rule must deduplicate them with max.
const (
	metricClusterReservedUnits     = "minerva.project.cluster.reserved_units"
	metricClusterReservedFunctions = "minerva.project.cluster.reserved_functions"
	metricClusterPlacementUnits    = "minerva.project.cluster.placement_units"
	metricClusterCapacityUnits     = "minerva.project.cluster.capacity_units"
	metricClusterFunctionPlacement = "minerva.project.cluster.function_placement"
	metricClusterFunctionCapacity  = "minerva.project.cluster.function_capacity"
	metricClusterAutoActivatedAt   = "minerva.project.cluster.auto_activated_timestamp"
	metricClusters                 = "minerva.project.clusters"
	metricCapacityPlaceable        = "minerva.project.capacity.placeable"
	metricCapacitySetting          = "minerva.project.capacity.setting"
)

// CapacitySettings are the per-environment inputs of the capacity notices
// (cluster-autoscaling-design.md 5.5). The alert rules read them as metrics, so
// one setting serves the rules and whatever project-admin decides by itself.
// Zero is a real value for each of them.
type CapacitySettings struct {
	// StandbyTarget is how many verified STANDBY clusters to keep.
	StandbyTarget int
	// StandbyLeadDays and HardwareLeadDays are how long preparing a spare and
	// procuring machines take; MarginDays is added to both.
	StandbyLeadDays  int
	HardwareLeadDays int
	MarginDays       int
	// MinRemainingUnits and MinRemainingFunctions raise a notice when less than
	// this can still be placed, however slowly usage grows. 0 turns it off.
	MinRemainingUnits     int
	MinRemainingFunctions int
	// AutoActivate lets project-admin activate a spare by itself once the
	// ACTIVE clusters' room falls below ActivateBelow (see ClusterActivator).
	// The thresholds also raise a notice when it is off.
	AutoActivate  bool
	ActivateBelow AutoActivationThresholds
}

// PlaceableCapacity is how much new Projects can still be placed on: the room
// below the placement lines of the ACTIVE clusters, and of the verified STANDBY
// ones that could be activated.
type PlaceableCapacity struct {
	ActiveUnits      int
	ActiveFunctions  int
	StandbyUnits     int
	StandbyFunctions int
}

// ComputePlaceableCapacity adds up what each cluster can still take. A cluster
// past either placement line takes no new Project (ProjectRepository.Create),
// so its room in the other dimension does not count.
func ComputePlaceableCapacity(clusters []projectrepo.Cluster, reserved map[string]projectrepo.ClusterUsage) PlaceableCapacity {
	var total PlaceableCapacity
	for _, c := range clusters {
		used := reserved[c.ID]
		units := c.PlacementUnits - used.Units
		functions := c.FunctionPlacement - used.Functions
		if units <= 0 || functions <= 0 {
			continue
		}
		switch {
		case c.State == projectrepo.ClusterActive:
			total.ActiveUnits += units
			total.ActiveFunctions += functions
		case c.State == projectrepo.ClusterStandby && c.Verified():
			total.StandbyUnits += units
			total.StandbyFunctions += functions
		}
	}
	return total
}

type clusterCapacityGauges struct {
	source   clusterLister
	settings CapacitySettings

	reservedUnits, reservedFunctions    metric.Int64ObservableGauge
	placementUnits, capacityUnits       metric.Int64ObservableGauge
	functionPlacement, functionCapacity metric.Int64ObservableGauge
	autoActivatedAt                     metric.Int64ObservableGauge
	clusters, placeable, setting        metric.Int64ObservableGauge
}

// RegisterClusterCapacityGauges reports every cluster's reserved quota and
// lines, the clusters per state, what can still be placed and the settings. The
// database is read on every collection. When it cannot be read, nothing is
// reported: absent series raise the "cannot judge" alert, where zeros would
// read as "no capacity left".
func RegisterClusterCapacityGauges(meter metric.Meter, source clusterLister, settings CapacitySettings) error {
	g := &clusterCapacityGauges{source: source, settings: settings}
	var errs []error
	gauge := func(name, description string) metric.Int64ObservableGauge {
		instrument, err := meter.Int64ObservableGauge(name, metric.WithDescription(description))
		errs = append(errs, err)
		return instrument
	}
	g.reservedUnits = gauge(metricClusterReservedUnits, "Quota units the cluster's live Projects have reserved")
	g.reservedFunctions = gauge(metricClusterReservedFunctions, "Functions the cluster's live Projects have reserved")
	g.placementUnits = gauge(metricClusterPlacementUnits, "Units at which no new Project is placed on the cluster")
	g.capacityUnits = gauge(metricClusterCapacityUnits, "Units a reservation on the cluster may not pass")
	g.functionPlacement = gauge(metricClusterFunctionPlacement, "Functions at which no new Project is placed on the cluster")
	g.functionCapacity = gauge(metricClusterFunctionCapacity, "Functions a reservation on the cluster may not pass")
	g.autoActivatedAt = gauge(metricClusterAutoActivatedAt, "Unix time project-admin activated the cluster by itself")
	g.clusters = gauge(metricClusters, "Registered workload clusters by state and whether their acceptance check is current")
	g.placeable = gauge(metricCapacityPlaceable, "Room new Projects can still be placed on, by dimension and by the state of the clusters")
	g.setting = gauge(metricCapacitySetting, "Settings of the capacity notices")
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("project: create cluster capacity gauges: %w", err)
	}
	if _, err := meter.RegisterCallback(g.observe,
		g.reservedUnits, g.reservedFunctions, g.placementUnits, g.capacityUnits,
		g.functionPlacement, g.functionCapacity, g.autoActivatedAt, g.clusters, g.placeable, g.setting); err != nil {
		return fmt.Errorf("project: register cluster capacity gauges: %w", err)
	}
	return nil
}

func (g *clusterCapacityGauges) observe(ctx context.Context, o metric.Observer) error {
	clusters, err := g.source.List(ctx)
	if err != nil {
		return fmt.Errorf("project: read clusters for the capacity gauges: %w", err)
	}
	reserved, err := g.source.ReservedUsage(ctx)
	if err != nil {
		return fmt.Errorf("project: read reserved quota for the capacity gauges: %w", err)
	}
	g.observeClusters(o, clusters, reserved)
	g.observeStateCounts(o, clusters)
	g.observePlaceable(o, ComputePlaceableCapacity(clusters, reserved))
	g.observeSettings(o)
	return nil
}

func (g *clusterCapacityGauges) observeClusters(o metric.Observer, clusters []projectrepo.Cluster, reserved map[string]projectrepo.ClusterUsage) {
	for _, c := range clusters {
		label := metric.WithAttributes(attribute.String("cluster", c.ID))
		used := reserved[c.ID]
		o.ObserveInt64(g.reservedUnits, int64(used.Units), label)
		o.ObserveInt64(g.reservedFunctions, int64(used.Functions), label)
		o.ObserveInt64(g.placementUnits, int64(c.PlacementUnits), label)
		o.ObserveInt64(g.capacityUnits, int64(c.CapacityUnits), label)
		o.ObserveInt64(g.functionPlacement, int64(c.FunctionPlacement), label)
		o.ObserveInt64(g.functionCapacity, int64(c.FunctionCapacity), label)
		if !c.AutoActivatedAt.IsZero() {
			o.ObserveInt64(g.autoActivatedAt, c.AutoActivatedAt.Unix(), label)
		}
	}
}

// observeStateCounts reports every combination, zeros included, so "no spare"
// is a value an alert can compare.
func (g *clusterCapacityGauges) observeStateCounts(o metric.Observer, clusters []projectrepo.Cluster) {
	type key struct {
		state    projectrepo.ClusterState
		verified bool
	}
	counts := map[key]int64{}
	for _, c := range clusters {
		counts[key{c.State, c.Verified()}]++
	}
	for _, state := range []projectrepo.ClusterState{projectrepo.ClusterStandby, projectrepo.ClusterActive, projectrepo.ClusterDraining} {
		for _, verified := range []bool{true, false} {
			o.ObserveInt64(g.clusters, counts[key{state, verified}], metric.WithAttributes(
				attribute.String("state", string(state)), attribute.Bool("verified", verified)))
		}
	}
}

func (g *clusterCapacityGauges) observePlaceable(o metric.Observer, p PlaceableCapacity) {
	for _, v := range []struct {
		dimension, source string
		value             int
	}{
		{"units", "active", p.ActiveUnits},
		{"units", "standby", p.StandbyUnits},
		{"functions", "active", p.ActiveFunctions},
		{"functions", "standby", p.StandbyFunctions},
	} {
		o.ObserveInt64(g.placeable, int64(v.value), metric.WithAttributes(
			attribute.String("dimension", v.dimension), attribute.String("source", v.source)))
	}
}

func (g *clusterCapacityGauges) observeSettings(o metric.Observer) {
	autoActivate := 0
	if g.settings.AutoActivate {
		autoActivate = 1
	}
	for name, value := range map[string]int{
		"auto_activate":                 autoActivate,
		"auto_activate_below_units":     g.settings.ActivateBelow.Units,
		"auto_activate_below_functions": g.settings.ActivateBelow.Functions,
		"standby_target":                g.settings.StandbyTarget,
		"standby_lead_days":             g.settings.StandbyLeadDays,
		"hardware_lead_days":            g.settings.HardwareLeadDays,
		"margin_days":                   g.settings.MarginDays,
		"min_remaining_units":           g.settings.MinRemainingUnits,
		"min_remaining_functions":       g.settings.MinRemainingFunctions,
	} {
		o.ObserveInt64(g.setting, int64(value), metric.WithAttributes(attribute.String("setting", name)))
	}
}
