package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

// ObjectStorageMeter is the Metering meter for object storage (ADR-0123). The
// bytes are those of tenant Buckets only: system buckets (ADR-0092) have no
// Bucket CRD, so they are never part of a Project's usage.
const ObjectStorageMeter = "object_storage"

// UsageRefreshInterval is how often Run re-measures every bucket. Measuring
// lists every object version, so it is periodic rather than per scrape.
const UsageRefreshInterval = 15 * time.Minute

// OTelMeterName is the meter the usage gauges are registered on.
const OTelMeterName = "github.com/lon9/minerva/services/storage"

// BucketUsage is one physical bucket's footprint. Bytes counts every stored
// object version, because noncurrent versions occupy storage too (ADR-0065).
type BucketUsage struct {
	Objects int64
	Bytes   int64
}

// ProjectUsage is one Project's footprint across its buckets.
type ProjectUsage struct {
	Buckets int64
	Objects int64
	Bytes   int64
}

// ErrPhysicalBucketNotFound is returned by a BucketUsageSource when the physical bucket
// no longer exists (purged while its CRD is still being finalized).
var ErrPhysicalBucketNotFound = errors.New("storage: bucket not found")

// BucketUsageSource measures a physical bucket (*seaweedfs.S3Backend).
type BucketUsageSource interface {
	BucketUsage(ctx context.Context, physicalName string) (BucketUsage, error)
}

// UsageCollector aggregates per-Project storage usage and exposes it as gauges
// (ADR-0087). Quotas are out of scope: it only measures. The gauges read the
// last successful scan, so a failing S3 gateway never blanks them.
type UsageCollector struct {
	kube   client.Reader
	cells  CellResolver
	logger *slog.Logger

	now func() time.Time

	mu         sync.RWMutex
	snapshot   map[string]ProjectUsage
	measuredAt time.Time
}

// NewUsageCollector returns a collector over the Bucket CRDs in kube and the
// physical buckets in each Bucket's cell (via cells). A nil logger discards logs.
func NewUsageCollector(kube client.Reader, cells CellResolver, logger *slog.Logger) *UsageCollector {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &UsageCollector{kube: kube, cells: cells, logger: logger, now: time.Now}
}

// Collect measures every provisioned bucket and returns usage keyed by project
// id. A soft-deleted bucket still occupies storage, so it counts until purged.
// A bucket without a physical name is not created yet and is skipped. Any
// measuring error aborts the scan so a partial result is never published.
func (u *UsageCollector) Collect(ctx context.Context) (map[string]ProjectUsage, error) {
	var buckets paasv1beta1.BucketList
	usage := map[string]ProjectUsage{}
	err := kubeclient.EachPage(ctx, u.kube, &buckets, kubeclient.DefaultPageSize, func() error {
		for i := range buckets.Items {
			b := &buckets.Items[i]
			if b.Status.PhysicalName == "" {
				continue
			}
			cell, err := u.cells.Get(ctx, b.Status.Cell)
			if err != nil {
				return fmt.Errorf("resolve cell of bucket %s/%s: %w", b.Namespace, b.Name, err)
			}
			measured, err := cell.Usage.BucketUsage(ctx, b.Status.PhysicalName)
			if errors.Is(err, ErrPhysicalBucketNotFound) {
				continue
			}
			if err != nil {
				return fmt.Errorf("measure bucket %s/%s: %w", b.Namespace, b.Name, err)
			}
			p := usage[b.Spec.ProjectID]
			p.Buckets++
			p.Objects += measured.Objects
			p.Bytes += measured.Bytes
			usage[b.Spec.ProjectID] = p
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan buckets: %w", err)
	}
	return usage, nil
}

// Refresh measures and, on success, replaces the published snapshot. On error
// the previous snapshot stays.
func (u *UsageCollector) Refresh(ctx context.Context) error {
	usage, err := u.Collect(ctx)
	if err != nil {
		return err
	}
	u.mu.Lock()
	u.snapshot = usage
	u.measuredAt = u.now()
	u.mu.Unlock()
	return nil
}

// SetClock replaces the clock that stamps each successful scan.
func (u *UsageCollector) SetClock(now func() time.Time) { u.now = now }

// Latest returns the object-version bytes per Project from the last successful
// scan, and when that scan finished (zero before the first one). It never
// scans: listing every object version is expensive (ADR-0123 Phase 0), so
// Metering reads the last result on its own schedule. A failed scan leaves the
// previous values and their time in place so staleness is visible.
func (u *UsageCollector) Latest(context.Context) (map[string]int64, time.Time, error) {
	u.mu.RLock()
	defer u.mu.RUnlock()
	bytes := make(map[string]int64, len(u.snapshot))
	for projectID, p := range u.snapshot {
		bytes[projectID] = p.Bytes
	}
	return bytes, u.measuredAt, nil
}

// Run refreshes immediately and then every interval until ctx ends. A failed
// scan is logged and retried on the next tick.
func (u *UsageCollector) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := u.Refresh(ctx); err != nil && ctx.Err() == nil {
			u.logger.WarnContext(ctx, "storage-controller: usage scan failed; keeping the previous snapshot", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Register adds the per-Project gauges to meter: storage_project_buckets,
// storage_project_objects and storage_project_bytes, labelled by project_id.
// project_id is a label here by ADR-0087's explicit allowance for this metric.
func (u *UsageCollector) Register(meter metric.Meter) error {
	gauges := []struct {
		name, desc string
		value      func(ProjectUsage) int64
	}{
		{"storage_project_buckets", "Buckets the Project holds in object storage", func(p ProjectUsage) int64 { return p.Buckets }},
		{"storage_project_objects", "Object versions the Project holds in object storage", func(p ProjectUsage) int64 { return p.Objects }},
		{"storage_project_bytes", "Bytes of all object versions the Project holds in object storage", func(p ProjectUsage) int64 { return p.Bytes }},
	}
	for _, g := range gauges {
		value := g.value
		if _, err := meter.Int64ObservableGauge(g.name,
			metric.WithDescription(g.desc),
			metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
				u.mu.RLock()
				defer u.mu.RUnlock()
				for projectID, p := range u.snapshot {
					o.Observe(value(p), metric.WithAttributes(attribute.String("project_id", projectID)))
				}
				return nil
			})); err != nil {
			return fmt.Errorf("register %s: %w", g.name, err)
		}
	}
	return nil
}
