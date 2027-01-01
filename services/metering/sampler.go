package metering

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/lon9/minerva/db/meteringrepo"
)

// DefaultSampleRetention is how long usage_samples are kept: past the late
// window plus a few days of outage slack (design 5).
const DefaultSampleRetention = 72 * time.Hour

// SampleStore is what the sampler needs from usage_samples.
type SampleStore interface {
	Append(ctx context.Context, samples []meteringrepo.Sample) error
	List(ctx context.Context, meter string, from, to time.Time) ([]meteringrepo.Sample, error)
	DeleteBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

// SnapshotMeter describes how one snapshot meter lands in usage_hourly.
type SnapshotMeter struct {
	// Name is the meter name the source declares.
	Name string
	// Service is the service column of the hourly row (e.g. "storage").
	Service string
	// Unit is the unit of the hourly quantity (e.g. "byte-second").
	Unit string
}

// SamplerConfig configures sampling and roll-up of one snapshot-type source.
type SamplerConfig struct {
	// Source names the collector_runs rows.
	Source string
	Meters []SnapshotMeter
	// MeasurePeriod is how often the source measures; the completeness
	// threshold is on its measurements, not on our sample rows.
	MeasurePeriod time.Duration
	LateWindow    time.Duration
	// Retention is how long samples are kept; zero means DefaultSampleRetention.
	Retention time.Duration
}

// Sampler turns a snapshot-type UsageSource into usage_samples (Sample, every
// ~10 minutes) and folds them into usage_hourly (Sync, every hour).
type Sampler struct {
	cfg     SamplerConfig
	source  UsageSource
	samples SampleStore
	hourly  HourlyStore
	orgs    OrganizationResolver
	ledger  hourLedger
	names   []string
}

// NewSampler wires a Sampler.
func NewSampler(cfg SamplerConfig, source UsageSource, samples SampleStore, hourly HourlyStore, runs RunStore, orgs OrganizationResolver) *Sampler {
	if cfg.LateWindow <= 0 {
		cfg.LateWindow = DefaultLateWindow
	}
	if cfg.Retention <= 0 {
		cfg.Retention = DefaultSampleRetention
	}
	names := make([]string, 0, len(cfg.Meters))
	for _, m := range cfg.Meters {
		names = append(names, m.Name)
	}
	return &Sampler{
		cfg: cfg, source: source, samples: samples, hourly: hourly, orgs: orgs, names: names,
		ledger: hourLedger{source: cfg.Source, meters: names, lateWindow: cfg.LateWindow, hourly: hourly, runs: runs},
	}
}

// Sample reads the source's latest measurement and appends it. The sample is
// stamped with the source's own measured_at, so the same measurement seen on
// two ticks is one sample. A snapshot cannot be fetched again later, so a
// sample whose Project has no resolvable Organization is still kept, under
// UnknownOrganization.
func (s *Sampler) Sample(ctx context.Context) error {
	snap, err := s.source.Snapshot(ctx, s.names)
	if err != nil {
		return fmt.Errorf("fetch snapshot: %w", err)
	}
	ids := make([]string, 0, len(snap.Values))
	for _, v := range snap.Values {
		ids = append(ids, v.ProjectID)
	}
	orgs, resolveErr := s.orgs.Resolve(ctx, ids)
	if resolveErr != nil {
		orgs = nil
	}
	samples := make([]meteringrepo.Sample, 0, len(snap.Values))
	for _, v := range snap.Values {
		if v.Value < 0 || math.IsNaN(v.Value) {
			return fmt.Errorf("%w: %s of project %s is %v", ErrUnexpectedSourceResponse, v.Meter, v.ProjectID, v.Value)
		}
		org := orgs[v.ProjectID]
		if org == "" {
			org = UnknownOrganization
		}
		samples = append(samples, meteringrepo.Sample{
			ProjectID: v.ProjectID, Meter: v.Meter, SampledAt: snap.MeasuredAt,
			OrganizationID: org, Value: int64(math.Round(v.Value)),
		})
	}
	if err := s.samples.Append(ctx, samples); err != nil {
		return fmt.Errorf("append samples: %w", err)
	}
	return nil
}

// Sync rolls up every unfinished hour in the horizon (see hourLedger.sync) and
// then drops samples past the retention.
func (s *Sampler) Sync(ctx context.Context, now time.Time, horizon time.Duration) error {
	if err := s.ledger.sync(ctx, now, horizon, s.RollUpHour); err != nil {
		return err
	}
	if _, err := s.samples.DeleteBefore(ctx, now.Add(-s.cfg.Retention)); err != nil {
		return fmt.Errorf("drop old samples: %w", err)
	}
	return nil
}

// RollUpHour folds the samples of [hour, hour+1h) into usage_hourly rows. It
// returns an error unless every row is complete, so the hour is retried and,
// past the late window, closed as a gap. A meter with no sample at all in the
// hour is an error rather than an empty result: it means the sampler was down,
// not that usage was zero.
func (s *Sampler) RollUpHour(ctx context.Context, hour, now time.Time) error {
	var rows []meteringrepo.HourlyRow
	var problems []error
	for _, meter := range s.cfg.Meters {
		samples, err := s.samples.List(ctx, meter.Name, hour, hour.Add(time.Hour))
		if err != nil {
			return s.ledger.fail(ctx, hour, now, fmt.Errorf("list samples: %w", err))
		}
		if len(samples) == 0 {
			problems = append(problems, fmt.Errorf("no samples of %s", meter.Name))
			continue
		}
		meterRows := s.hourlyRows(meter, samples, hour, now)
		problems = append(problems, s.incompleteProblems(samples, meterRows, hour)...)
		rows = append(rows, meterRows...)
	}
	if err := s.hourly.Upsert(ctx, rows); err != nil {
		return s.ledger.fail(ctx, hour, now, fmt.Errorf("write usage: %w", err))
	}
	if len(problems) > 0 {
		return s.ledger.fail(ctx, hour, now, errors.Join(problems...))
	}
	return s.ledger.runs.Record(ctx, s.cfg.Source, hour, meteringrepo.RunOK, "", now)
}

// incompleteProblems names the incomplete rows that count as a failure of the
// source. A row is excused when the source measured the hour well and the
// series only lacks measurements from before the Project existed or after it
// was deleted: its hour stays incomplete (no quantity), but the run is not
// failed for it. A row with a hole in the middle, or any row of an hour the
// source itself missed, is still a failure.
func (s *Sampler) incompleteProblems(samples []meteringrepo.Sample, rows []meteringrepo.HourlyRow, hour time.Time) []error {
	var all []Observation
	byProject := map[string][]Observation{}
	for _, x := range samples {
		o := Observation{MeasuredAt: x.SampledAt, Value: x.Value}
		all = append(all, o)
		byProject[x.ProjectID] = append(byProject[x.ProjectID], o)
	}
	covered := SourceCovered(all, hour, s.cfg.MeasurePeriod)
	var problems []error
	for _, r := range rows {
		if r.Complete {
			continue
		}
		if covered && r.OrganizationID != UnknownOrganization && WithinLifetime(byProject[r.ProjectID], all, hour) {
			continue
		}
		problems = append(problems, fmt.Errorf("%s of project %s is incomplete", r.Meter, r.ProjectID))
	}
	return problems
}

// hourlyRows builds one row per project from one meter's samples (oldest
// first). The organization is the one on the project's latest sample.
func (s *Sampler) hourlyRows(meter SnapshotMeter, samples []meteringrepo.Sample, hour, now time.Time) []meteringrepo.HourlyRow {
	byProject := map[string][]Observation{}
	orgOf := map[string]string{}
	var order []string
	for _, x := range samples {
		if _, seen := byProject[x.ProjectID]; !seen {
			order = append(order, x.ProjectID)
		}
		byProject[x.ProjectID] = append(byProject[x.ProjectID], Observation{MeasuredAt: x.SampledAt, Value: x.Value})
		orgOf[x.ProjectID] = x.OrganizationID
	}
	rows := make([]meteringrepo.HourlyRow, 0, len(order))
	for _, project := range order {
		agg := AggregateHour(byProject[project], hour, s.cfg.MeasurePeriod)
		row := meteringrepo.HourlyRow{
			ProjectID: project, Service: meter.Service, Meter: meter.Name,
			PeriodStart: hour, OrganizationID: orgOf[project], Unit: meter.Unit, CollectedAt: now,
		}
		if agg.Complete && row.OrganizationID != UnknownOrganization {
			q := *agg.Quantity
			row.Quantity, row.Complete = &q, true
		}
		rows = append(rows, row)
	}
	return rows
}
