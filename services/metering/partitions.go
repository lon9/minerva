package metering

import (
	"context"
	"fmt"
	"time"
)

// DefaultRetentionMonths is how long the hourly granularity is kept (design 5).
const DefaultRetentionMonths = 13

// PartitionStore is what partition management needs from usage_hourly.
type PartitionStore interface {
	EnsurePartitions(ctx context.Context, from, to time.Time) error
	// DropPartitionsBefore must keep a month whose daily rollup is not done.
	DropPartitionsBefore(ctx context.Context, cutoff time.Time) (int, error)
}

// PartitionConfig configures partition management.
type PartitionConfig struct {
	// RetentionMonths is how long hourly rows are kept.
	RetentionMonths int
}

// Partitions prepares the monthly usage_hourly partitions ahead of time and
// drops the old ones.
type Partitions struct {
	cfg   PartitionConfig
	store PartitionStore
}

// NewPartitions wires Partitions.
func NewPartitions(cfg PartitionConfig, store PartitionStore) *Partitions {
	if cfg.RetentionMonths <= 0 {
		cfg.RetentionMonths = DefaultRetentionMonths
	}
	return &Partitions{cfg: cfg, store: store}
}

// Maintain makes sure the partitions of the current and the next month exist
// (there is no default partition, so an unprepared hour fails loudly), then
// drops whole partitions older than the retention. Nothing is dropped if
// the partitions could not be ensured. It is idempotent.
func (p *Partitions) Maintain(ctx context.Context, now time.Time) error {
	month := monthOf(now)
	if err := p.store.EnsurePartitions(ctx, month, month.AddDate(0, 1, 0)); err != nil {
		return fmt.Errorf("ensure partitions: %w", err)
	}
	if _, err := p.store.DropPartitionsBefore(ctx, now.UTC().AddDate(0, -p.cfg.RetentionMonths, 0)); err != nil {
		return fmt.Errorf("drop old partitions: %w", err)
	}
	return nil
}

func monthOf(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
}
