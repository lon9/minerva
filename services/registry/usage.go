package registry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// RegistryStorageMeter is the Metering meter for registry storage (ADR-0123).
const RegistryStorageMeter = "registry_storage"

// UsageRefreshInterval is how often Run rescans zot. The scan reads every
// manifest, so it is periodic rather than per Prometheus scrape.
const UsageRefreshInterval = 15 * time.Minute

// ProjectUsage is one Project's footprint in the registry. Bytes counts each
// distinct blob once per Project: layers shared across its tags and repositories
// are stored once, so they are billed (later) once.
type ProjectUsage struct {
	Repositories int
	Tags         int
	Bytes        int64
}

// usageSource is the zot surface the usage scan reads (*ZotClient).
type usageSource interface {
	ListAllRepositories(ctx context.Context) ([]string, error)
	ListTags(ctx context.Context, projectID, repository string) ([]string, error)
	ManifestBlobs(ctx context.Context, projectID, repository, reference string) ([]Blob, error)
}

// UsageCollector aggregates per-Project registry usage and exposes it as gauges
// (ADR-0087). Quotas are out of scope (ADR-0073): it only measures. The gauges
// read the last successful scan, so a failing zot never blanks them.
type UsageCollector struct {
	src    usageSource
	logger *slog.Logger

	now func() time.Time

	mu         sync.RWMutex
	snapshot   map[string]ProjectUsage
	measuredAt time.Time
}

// NewUsageCollector returns a collector over src. A nil logger discards logs.
func NewUsageCollector(src usageSource, logger *slog.Logger) *UsageCollector {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &UsageCollector{src: src, logger: logger, now: time.Now}
}

// Collect scans zot and returns usage keyed by project id. Repositories whose
// name is not `<project_id>/...` are ignored. A repository or tag that vanishes
// mid-scan is skipped; any other error aborts the scan so a partial result is
// never published.
func (u *UsageCollector) Collect(ctx context.Context) (map[string]ProjectUsage, error) {
	names, err := u.src.ListAllRepositories(ctx)
	if err != nil {
		return nil, fmt.Errorf("list repositories: %w", err)
	}
	usage := map[string]ProjectUsage{}
	seen := map[string]map[string]struct{}{} // project -> blob digests already counted
	for _, name := range names {
		projectID, repo, ok := strings.Cut(name, "/")
		if !ok || !projectIDPattern.MatchString(projectID) {
			continue
		}
		tags, err := u.src.ListTags(ctx, projectID, repo)
		if errors.Is(err, ErrRepositoryNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list tags of %s: %w", name, err)
		}
		if seen[projectID] == nil {
			seen[projectID] = map[string]struct{}{}
		}
		p := usage[projectID]
		p.Repositories++
		for _, tag := range tags {
			blobs, err := u.src.ManifestBlobs(ctx, projectID, repo, tag)
			if errors.Is(err, ErrRepositoryNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("read manifest of %s:%s: %w", name, tag, err)
			}
			p.Tags++
			for _, b := range blobs {
				if _, dup := seen[projectID][b.Digest]; dup {
					continue
				}
				seen[projectID][b.Digest] = struct{}{}
				p.Bytes += b.Size
			}
		}
		usage[projectID] = p
	}
	return usage, nil
}

// Refresh scans zot and, on success, replaces the published snapshot. On error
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

// Latest returns the distinct blob bytes per Project from the last successful
// scan, and when that scan finished (zero before the first one). It does not
// scan: Metering (ADR-0123) reads this on its own schedule, and a failed scan
// leaves the previous values and their time in place so staleness is visible.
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
			u.logger.WarnContext(ctx, "registry-admin: usage scan failed; keeping the previous snapshot", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Register adds the per-Project gauges to meter: registry_project_repositories,
// registry_project_tags and registry_project_bytes, labelled by project_id.
// project_id is a label here by ADR-0087's explicit allowance for this metric.
func (u *UsageCollector) Register(meter metric.Meter) error {
	gauges := []struct {
		name, desc string
		value      func(ProjectUsage) int64
	}{
		{"registry_project_repositories", "Repositories the Project holds in the registry", func(p ProjectUsage) int64 { return int64(p.Repositories) }},
		{"registry_project_tags", "Tags the Project holds in the registry", func(p ProjectUsage) int64 { return int64(p.Tags) }},
		{"registry_project_bytes", "Distinct blob bytes the Project holds in the registry", func(p ProjectUsage) int64 { return p.Bytes }},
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
