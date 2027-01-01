package metering

import (
	"context"
	"errors"
	"time"
)

// IntervalSyncer is what the Runner needs from a Collector.
type IntervalSyncer interface {
	Sync(ctx context.Context, now time.Time, horizon time.Duration) error
}

// SnapshotSyncer is what the Runner needs from a Sampler.
type SnapshotSyncer interface {
	Sample(ctx context.Context) error
	Sync(ctx context.Context, now time.Time, horizon time.Duration) error
}

// PartitionMaintainer is what the Runner needs from Partitions.
type PartitionMaintainer interface {
	Maintain(ctx context.Context, now time.Time) error
}

// RunnerConfig configures a Runner.
type RunnerConfig struct {
	// Horizon is how far back each tick looks for hours that are not finished
	// (ok or gap). The first tick after a start or a long outage is therefore
	// the backfill; later ticks only find the current hour.
	Horizon time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Runner is the leader's work: one Tick runs every part of collection in the
// order that keeps the data consistent. Each part is idempotent, so a tick may
// repeat or be repeated by another replica after a leader change.
type Runner struct {
	cfg        RunnerConfig
	collectors []IntervalSyncer
	samplers   []SnapshotSyncer
	rollup     IntervalSyncer
	partitions PartitionMaintainer
}

// NewRunner wires an empty Runner; add its parts before the first Tick.
func NewRunner(cfg RunnerConfig) *Runner {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Runner{cfg: cfg}
}

// AddCollector adds an interval source.
func (r *Runner) AddCollector(c IntervalSyncer) { r.collectors = append(r.collectors, c) }

// AddSampler adds a snapshot source.
func (r *Runner) AddSampler(s SnapshotSyncer) { r.samplers = append(r.samplers, s) }

// SetRollup sets the daily rollup, run after every source has synced.
func (r *Runner) SetRollup(rollup IntervalSyncer) { r.rollup = rollup }

// SetPartitions sets the partition maintenance, run first so an hour never
// lands on a month without a partition.
func (r *Runner) SetPartitions(p PartitionMaintainer) { r.partitions = p }

// Tick runs partitions, then takes the snapshot samples, then syncs every
// source, and last rolls the settled days up. A failing part is reported but
// does not stop the others (one source being down must not stop the rest); the
// errors are joined. It stops early only when ctx is done.
func (r *Runner) Tick(ctx context.Context) error {
	now := r.cfg.Now()
	var errs []error
	// step runs one part unless ctx is done, and reports whether to go on.
	step := func(run func() error) bool {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			return false
		}
		if err := run(); err != nil {
			errs = append(errs, err)
		}
		return true
	}
	if r.partitions != nil && !step(func() error { return r.partitions.Maintain(ctx, now) }) {
		return errors.Join(errs...)
	}
	for _, s := range r.samplers {
		if !step(func() error { return s.Sample(ctx) }) {
			return errors.Join(errs...)
		}
	}
	for _, c := range r.collectors {
		if !step(func() error { return c.Sync(ctx, now, r.cfg.Horizon) }) {
			return errors.Join(errs...)
		}
	}
	for _, s := range r.samplers {
		if !step(func() error { return s.Sync(ctx, now, r.cfg.Horizon) }) {
			return errors.Join(errs...)
		}
	}
	if r.rollup != nil && !step(func() error { return r.rollup.Sync(ctx, now, r.cfg.Horizon) }) {
		return errors.Join(errs...)
	}
	return errors.Join(errs...)
}
