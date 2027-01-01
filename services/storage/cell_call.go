package storage

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// DefaultCellCallTimeout bounds one call to a cell's SeaweedFS so a cell that
// hangs frees its reconcile worker instead of holding it forever.
const DefaultCellCallTimeout = 30 * time.Second

// Values of the "operation" attribute of the cell call metrics.
const (
	opEnsureBucket     = "ensure_bucket"
	opEnableVersioning = "enable_versioning"
	opDeleteBucket     = "delete_bucket"
)

// CellMetrics records every call to a cell's SeaweedFS, labelled by cell, so
// one unhealthy cell is visible on its own.
type CellMetrics struct {
	calls    metric.Int64Counter
	duration metric.Float64Histogram
}

// NewCellMetrics creates the instruments on meter.
func NewCellMetrics(meter metric.Meter) (*CellMetrics, error) {
	calls, err := meter.Int64Counter("minerva.storage.cell.calls",
		metric.WithDescription("Calls to a storage cell's SeaweedFS by cell, operation and result"))
	if err != nil {
		return nil, fmt.Errorf("storage: create cell calls counter: %w", err)
	}
	duration, err := meter.Float64Histogram("minerva.storage.cell.call.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of calls to a storage cell's SeaweedFS by cell and operation"))
	if err != nil {
		return nil, fmt.Errorf("storage: create cell call duration histogram: %w", err)
	}
	return &CellMetrics{calls: calls, duration: duration}, nil
}

func (m *CellMetrics) record(ctx context.Context, cell, operation string, d time.Duration, err error) {
	if m == nil {
		return
	}
	result := "ok"
	if err != nil {
		result = "error"
	}
	m.calls.Add(ctx, 1, metric.WithAttributes(
		attribute.String("cell", cell), attribute.String("operation", operation), attribute.String("result", result)))
	m.duration.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("cell", cell), attribute.String("operation", operation)))
}

// callCell runs one call against a cell with the per-call timeout and records
// it. The timeout is per call, so a hung cell costs a worker at most that long.
func (r *BucketReconciler) callCell(ctx context.Context, cell, operation string, fn func(context.Context) error) error {
	timeout := r.CellCallTimeout
	if timeout <= 0 {
		timeout = DefaultCellCallTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	err := fn(callCtx)
	r.CellMetrics.record(ctx, cell, operation, time.Since(start), err)
	return err
}
