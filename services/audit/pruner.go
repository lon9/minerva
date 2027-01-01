package audit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
)

// retentionDays is each retention_class's period in days. It mirrors the
// finite set the partition key admits (audit-log-design.md 4.1節); a class
// missing here is never dropped.
var retentionDays = map[string]int{
	"30d":  30,
	"90d":  90,
	"365d": 365,
}

// PartitionStore is the pruning job's view of audit_events.
// *auditchrepo.PartitionRepository satisfies it.
type PartitionStore interface {
	Partitions(ctx context.Context) ([]auditchrepo.Partition, error)
	ProjectExtents(ctx context.Context, p auditchrepo.Partition) ([]auditchrepo.ProjectExtent, error)
	DropPartition(ctx context.Context, p auditchrepo.Partition) error
}

// PruneRuns reads the archive watermark. *auditrepo.ArchiveRunRepository
// satisfies it.
type PruneRuns interface {
	LatestSucceeded(ctx context.Context, projectID string) (auditrepo.SucceededRun, bool, error)
}

// PrunerConfig tunes Pruner.
type PrunerConfig struct {
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// HeldPartition is an expired partition that was not dropped, and why. A held
// partition costs storage only; no data is lost (4.3節). ProjectID is empty when
// the reason is not about one project.
//
// WatermarkLag is how far the project's last succeeded archive watermark trails
// the clock: a stalled archive is a lag that keeps growing. It is zero when
// there is no watermark to measure (no run has succeeded, or the hold is not
// about a project).
type HeldPartition struct {
	Partition    auditchrepo.Partition
	ProjectID    string
	Reason       string
	WatermarkLag time.Duration
}

// PruneResult is what one Prune call did.
type PruneResult struct {
	Dropped    []auditchrepo.Partition
	Held       []HeldPartition
	NotExpired int
}

// Pruner drops expired audit_events partitions, but only once everything in
// them that an archive-enabled project asked to keep has been exported
// (audit-log-design.md 4.3節).
type Pruner struct {
	parts    PartitionStore
	policies PolicyReader
	runs     PruneRuns
	cfg      PrunerConfig
}

func NewPruner(parts PartitionStore, policies PolicyReader, runs PruneRuns, cfg PrunerConfig) *Pruner {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Pruner{parts: parts, policies: policies, runs: runs, cfg: cfg}
}

// Prune examines every partition and drops those that are expired and safe.
//
// A partition is expired once its month has ended and the class's retention has
// then elapsed. It is safe when every archive-enabled project that has rows in
// it has a succeeded run whose watermark is strictly past that project's newest
// recorded_at there. Projects with archive off are ignored: their data is
// deleted on schedule, whether or not it was exported.
//
// Anything uncertain holds the partition instead of dropping it: an unknown
// class, an unreadable policy, run or extent. A failure on one partition does
// not stop the others; all failures are returned together.
func (p *Pruner) Prune(ctx context.Context) (PruneResult, error) {
	parts, err := p.parts.Partitions(ctx)
	if err != nil {
		return PruneResult{}, fmt.Errorf("audit: prune: list partitions: %w", err)
	}
	now := p.cfg.Now().UTC()
	var res PruneResult
	var failures []error
	for _, part := range parts {
		expires, ok := partitionExpiry(part)
		if !ok {
			res.Held = append(res.Held, HeldPartition{Partition: part, Reason: fmt.Sprintf("unknown retention class %q", part.RetentionClass)})
			continue
		}
		if now.Before(expires) {
			res.NotExpired++
			continue
		}
		held, err := p.blockers(ctx, part, now)
		if err != nil {
			failures = append(failures, fmt.Errorf("partition (%s, %d): %w", part.RetentionClass, part.Month, err))
			continue
		}
		if len(held) > 0 {
			res.Held = append(res.Held, held...)
			continue
		}
		if err := p.parts.DropPartition(ctx, part); err != nil {
			failures = append(failures, fmt.Errorf("partition (%s, %d): %w", part.RetentionClass, part.Month, err))
			continue
		}
		res.Dropped = append(res.Dropped, part)
	}
	if len(failures) > 0 {
		return res, fmt.Errorf("audit: prune: %d partitions failed: %w", len(failures), errors.Join(failures...))
	}
	return res, nil
}

// blockers returns why part cannot be dropped yet: one entry per archive-enabled
// project whose export has not caught up. Empty means safe. An error means the
// state could not be determined, which also must not drop.
func (p *Pruner) blockers(ctx context.Context, part auditchrepo.Partition, now time.Time) ([]HeldPartition, error) {
	extents, err := p.parts.ProjectExtents(ctx, part)
	if err != nil {
		return nil, fmt.Errorf("read newest rows: %w", err)
	}
	var held []HeldPartition
	for _, e := range extents {
		policy, err := p.policies.Get(ctx, e.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("read retention policy of project %s: %w", e.ProjectID, err)
		}
		if !policy.ArchiveEnabled {
			continue
		}
		run, ok, err := p.runs.LatestSucceeded(ctx, e.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("read archive runs of project %s: %w", e.ProjectID, err)
		}
		switch {
		case !ok:
			held = append(held, HeldPartition{Partition: part, ProjectID: e.ProjectID, Reason: "archive is enabled but no run has succeeded yet"})
		case !run.Watermark.After(e.MaxRecordedAt):
			held = append(held, HeldPartition{Partition: part, ProjectID: e.ProjectID,
				Reason: fmt.Sprintf("archive watermark %s is not past the newest row recorded at %s",
					run.Watermark.UTC().Format(time.RFC3339Nano), e.MaxRecordedAt.UTC().Format(time.RFC3339Nano)),
				WatermarkLag: now.Sub(run.Watermark)})
		}
	}
	return held, nil
}

// partitionExpiry is the instant a partition becomes droppable: the end of its
// month plus its class's retention. ok is false for a class this build does not
// know, which is never dropped.
func partitionExpiry(part auditchrepo.Partition) (time.Time, bool) {
	days, ok := retentionDays[part.RetentionClass]
	if !ok {
		return time.Time{}, false
	}
	year, month := part.Month/100, time.Month(part.Month%100)
	monthEnd := time.Date(year, month+1, 1, 0, 0, 0, 0, time.UTC) // month+1 = 13 rolls into January
	return monthEnd.AddDate(0, 0, days), true
}
