package storage

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// DefaultCellProbeInterval is how often each storage cell is asked whether it answers.
const DefaultCellProbeInterval = time.Minute

// CellProber notices a cell that stopped or started answering. A provisioned Bucket is not
// reconciled by itself, so it would stay Ready through an outage. The prober only hands the
// cell's Buckets to the BucketReconciler, whose own calls decide Ready, so a probe that is wrong
// changes no status. One call per cell, however many Buckets it holds.
type CellProber struct {
	Reader client.Reader
	Cells  CellResolver
	// Events receives the Buckets to reconcile.
	Events chan<- event.GenericEvent
	// Interval and Timeout fall back to DefaultCellProbeInterval and DefaultCellCallTimeout.
	Interval, Timeout time.Duration

	// down holds the cells the last probe could not reach.
	down map[string]bool
}

// NeedLeaderElection keeps the probe next to the reconciler.
func (p *CellProber) NeedLeaderElection() bool { return true }

// Start probes until ctx ends.
func (p *CellProber) Start(ctx context.Context) error {
	interval := p.Interval
	if interval <= 0 {
		interval = DefaultCellProbeInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := p.Probe(ctx); err != nil && ctx.Err() == nil {
				slog.ErrorContext(ctx, "storage: probe cells", "error", err)
			}
		}
	}
}

// Probe asks every cell once and enqueues the Buckets of those whose answer changed.
func (p *CellProber) Probe(ctx context.Context) error {
	var cells paasv1beta1.StorageCellList
	if err := p.Reader.List(ctx, &cells); err != nil {
		return fmt.Errorf("storage: list storage cells: %w", err)
	}
	changed := map[string]bool{}
	for i := range cells.Items {
		name := cells.Items[i].Name
		err := p.ping(ctx, name)
		if (err != nil) == p.down[name] {
			continue
		}
		if err != nil {
			slog.WarnContext(ctx, "storage: cell does not answer", "cell", name, "error", err)
		} else {
			slog.InfoContext(ctx, "storage: cell answers again", "cell", name)
		}
		changed[name] = err != nil
	}
	if len(changed) == 0 {
		return nil
	}
	var buckets paasv1beta1.BucketList
	if err := p.Reader.List(ctx, &buckets); err != nil {
		return fmt.Errorf("storage: list buckets: %w", err)
	}
	for i := range buckets.Items {
		if _, ok := changed[buckets.Items[i].Status.Cell]; !ok {
			continue
		}
		select {
		case p.Events <- event.GenericEvent{Object: &buckets.Items[i]}:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	// Recorded only now: a change whose Buckets could not be handed over is seen again.
	if p.down == nil {
		p.down = map[string]bool{}
	}
	for name, down := range changed {
		p.down[name] = down
	}
	return nil
}

func (p *CellProber) ping(ctx context.Context, name string) error {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = DefaultCellCallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cell, err := p.Cells.Get(ctx, name)
	if err != nil {
		return err
	}
	return cell.Backend.Ping(ctx)
}
