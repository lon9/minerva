package metering

import (
	"context"
	"fmt"
	"time"
)

// SamplePeriod is how often a snapshot source is sampled (design 4).
const SamplePeriod = 10 * time.Minute

// snapshotUnit is the unit of an hourly row built from snapshot samples: the
// mean bytes over the hour times 3600.
const snapshotUnit = "byte_seconds"

// MeterDef is one meter of the catalog (design 5): where it comes from, how it
// is fetched and the unit of its hourly quantity.
type MeterDef struct {
	Name string
	Kind MeterKind
	// Source is the UsageSource that serves it (Source.Name).
	Source string
	// Unit is the unit of the hourly quantity.
	Unit string
	// Service is the service column of the hourly row. Empty for the meters
	// whose source reports it per value (compute_*).
	Service string
}

// SourceDef is one UsageSource Metering collects from.
type SourceDef struct {
	// Name names collector_runs rows and selects the source's connection.
	Name string
	// MeasurePeriod is how often a snapshot source measures; zero for interval
	// sources.
	MeasurePeriod time.Duration
}

var sources = []SourceDef{
	{Name: "workloadobs"},
	{Name: "build"},
	{Name: "registry", MeasurePeriod: 15 * time.Minute},
	{Name: "storage", MeasurePeriod: 15 * time.Minute},
	// database-admin reads the CRDs on each call, so the sampling period is
	// its effective measurement period.
	{Name: "database", MeasurePeriod: SamplePeriod},
	// application-admin lists the Volume CRDs on each call, like database-admin.
	{Name: "application", MeasurePeriod: SamplePeriod},
}

var meters = []MeterDef{
	{Name: "compute_cpu", Kind: MeterInterval, Source: "workloadobs", Unit: "core_seconds"},
	{Name: "compute_memory", Kind: MeterInterval, Source: "workloadobs", Unit: "byte_seconds"},
	{Name: "build", Kind: MeterInterval, Source: "build", Unit: "seconds", Service: "build"},
	{Name: "registry_storage", Kind: MeterSnapshot, Source: "registry", Unit: snapshotUnit, Service: "registry"},
	{Name: "object_storage", Kind: MeterSnapshot, Source: "storage", Unit: snapshotUnit, Service: "storage"},
	{Name: "database_storage", Kind: MeterSnapshot, Source: "database", Unit: snapshotUnit, Service: "database"},
	{Name: "volume_storage", Kind: MeterSnapshot, Source: "application", Unit: snapshotUnit, Service: "application"},
}

// Sources returns the catalog's sources.
func Sources() []SourceDef { return append([]SourceDef(nil), sources...) }

// Meters returns the catalog's meters.
func Meters() []MeterDef { return append([]MeterDef(nil), meters...) }

func metersOf(source string, kind MeterKind) []MeterDef {
	var out []MeterDef
	for _, m := range meters {
		if m.Source == source && m.Kind == kind {
			out = append(out, m)
		}
	}
	return out
}

// CollectorConfigFor builds the collector config of an interval source. ok is
// false when the source is unknown or serves no interval meter.
func CollectorConfigFor(source string, lateWindow time.Duration) (CollectorConfig, bool) {
	defs := metersOf(source, MeterInterval)
	if len(defs) == 0 {
		return CollectorConfig{}, false
	}
	cfg := CollectorConfig{Source: source, LateWindow: lateWindow, Units: map[string]string{}}
	for _, m := range defs {
		cfg.Meters = append(cfg.Meters, m.Name)
		cfg.Units[m.Name] = m.Unit
	}
	return cfg, true
}

// SamplerConfigFor builds the sampler config of a snapshot source. ok is false
// when the source is unknown or serves no snapshot meter.
func SamplerConfigFor(source string, lateWindow time.Duration) (SamplerConfig, bool) {
	defs := metersOf(source, MeterSnapshot)
	if len(defs) == 0 {
		return SamplerConfig{}, false
	}
	cfg := SamplerConfig{Source: source, LateWindow: lateWindow}
	for _, s := range sources {
		if s.Name == source {
			cfg.MeasurePeriod = s.MeasurePeriod
		}
	}
	for _, m := range defs {
		cfg.Meters = append(cfg.Meters, SnapshotMeter{Name: m.Name, Service: m.Service, Unit: m.Unit})
	}
	return cfg, true
}

// VerifySource checks at startup that the source declares every catalog meter
// it is meant to serve, with the catalog's kind. A source may declare more.
func VerifySource(ctx context.Context, name string, src UsageSource) error {
	var want []MeterDef
	for _, m := range meters {
		if m.Source == name {
			want = append(want, m)
		}
	}
	if len(want) == 0 {
		return fmt.Errorf("metering: unknown source %q", name)
	}
	declared, err := src.SupportedMeters(ctx)
	if err != nil {
		return fmt.Errorf("metering: source %s: list supported meters: %w", name, err)
	}
	for _, m := range want {
		kind, ok := declared[m.Name]
		switch {
		case !ok:
			return fmt.Errorf("metering: source %s does not declare meter %s", name, m.Name)
		case kind != m.Kind:
			return fmt.Errorf("metering: source %s declares meter %s with a different kind", name, m.Name)
		}
	}
	return nil
}
