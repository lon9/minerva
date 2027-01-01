package metering

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/meteringrepo"
)

// RollupSource names the collector_runs rows that record a finished day
// rollup (period_start is the start of the UTC day).
const RollupSource = "rollup:daily"

// DailyStore is what the rollup needs from usage_daily.
type DailyStore interface {
	RollupDay(ctx context.Context, day time.Time) (int64, error)
}

// RollupConfig configures the daily rollup.
type RollupConfig struct {
	// LateWindow must equal the collectors' window: a day is rolled up only
	// once its last hour can no longer change.
	LateWindow time.Duration
}

// Rollup turns settled days of usage_hourly into usage_daily (design 5). It
// must run after the collectors' Sync in the same tick, so the hours of the
// day are already closed.
type Rollup struct {
	cfg   RollupConfig
	daily DailyStore
	runs  RunStore
}

// NewRollup wires a Rollup.
func NewRollup(cfg RollupConfig, daily DailyStore, runs RunStore) *Rollup {
	if cfg.LateWindow <= 0 {
		cfg.LateWindow = DefaultLateWindow
	}
	return &Rollup{cfg: cfg, daily: daily, runs: runs}
}

// Sync rolls up every settled day in [day(now-horizon), last settled day] that
// has no ok run yet, oldest first. A failed day is recorded and retried by the
// next Sync; the remaining days are still attempted, and the failures are
// returned together.
func (r *Rollup) Sync(ctx context.Context, now time.Time, horizon time.Duration) error {
	var errs []error
	for day := startOfDay(now.Add(-horizon)); r.settled(day, now); day = day.AddDate(0, 0, 1) {
		if err := r.syncDay(ctx, day, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (r *Rollup) settled(day, now time.Time) bool {
	return !now.Before(day.AddDate(0, 0, 1).Add(r.cfg.LateWindow))
}

func (r *Rollup) syncDay(ctx context.Context, day, now time.Time) error {
	run, err := r.runs.Get(ctx, RollupSource, day)
	switch {
	case err == nil && run.Status == meteringrepo.RunOK:
		return nil
	case err != nil && !errors.Is(err, meteringrepo.ErrNotFound):
		return fmt.Errorf("get rollup run %s: %w", day.Format("2006-01-02"), err)
	}
	if _, err := r.daily.RollupDay(ctx, day); err != nil {
		cause := fmt.Errorf("rollup %s: %w", day.Format("2006-01-02"), err)
		if recErr := r.runs.Record(ctx, RollupSource, day, meteringrepo.RunFailed, cause.Error(), now); recErr != nil {
			return errors.Join(cause, recErr)
		}
		return cause
	}
	return r.runs.Record(ctx, RollupSource, day, meteringrepo.RunOK, "", now)
}

func startOfDay(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}
