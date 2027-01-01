package metering

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/lon9/minerva/db/meteringrepo"
)

// UnknownOrganization is the organization_id of a row whose Project could not
// be resolved before the late-tolerance window ended (design 8). Such a row is
// always incomplete.
const UnknownOrganization = "unknown"

// DefaultLateWindow is how long an hour stays rewritable after it ends: it
// absorbs scrape delay and rule-evaluation lag (design 4).
const DefaultLateWindow = 3 * time.Hour

// HourlyStore is what the collector needs from usage_hourly.
type HourlyStore interface {
	Upsert(ctx context.Context, rows []meteringrepo.HourlyRow) error
	ListPeriod(ctx context.Context, periodStart time.Time, meters []string) ([]meteringrepo.HourlyRow, error)
	CloseBefore(ctx context.Context, periodEnd, now time.Time) (int64, error)
}

// RunStore is what the collector needs from collector_runs.
type RunStore interface {
	Record(ctx context.Context, source string, periodStart time.Time, status meteringrepo.RunStatus, lastError string, now time.Time) error
	Get(ctx context.Context, source string, periodStart time.Time) (meteringrepo.CollectorRun, error)
	// FailedSources lists the sources starting with prefix whose run for
	// periodStart is failed.
	FailedSources(ctx context.Context, prefix string, periodStart time.Time) ([]string, error)
}

// ClusterRunSource names the collector_runs rows of one cluster of a source
// (design 5: one run per cluster, so a down cluster is visible on its own).
func ClusterRunSource(source, clusterID string) string {
	return clusterRunPrefix(source) + clusterID
}

func clusterRunPrefix(source string) string { return source + "/cluster:" }

// OrganizationResolver maps Project ids to the Organization they belong to now.
// A Project it does not know is absent from the result.
type OrganizationResolver interface {
	Resolve(ctx context.Context, projectIDs []string) (map[string]string, error)
}

// CollectorConfig configures the collection of one interval-type source.
type CollectorConfig struct {
	// Source names the collector_runs rows (one source = one run per hour).
	Source string
	// Meters are the interval meters fetched from the source.
	Meters []string
	// LateWindow is how long after an hour ends it may still be rewritten.
	LateWindow time.Duration
	// Units is the unit each meter must be reported in. A value in another
	// unit fails the hour (a source changing its unit silently would otherwise
	// mix scales in one series). A meter without an entry is not checked.
	Units map[string]string
	// Retention, when set, is told the Prometheus retention the source
	// reports on every answered hour.
	Retention RetentionObserver
}

// Collector turns one interval-type UsageSource into usage_hourly rows.
// Every write is idempotent, so replicas or retries may repeat any step.
type Collector struct {
	cfg    CollectorConfig
	source UsageSource
	hourly HourlyStore
	runs   RunStore
	orgs   OrganizationResolver
	ledger hourLedger
}

// NewCollector wires a Collector.
func NewCollector(cfg CollectorConfig, source UsageSource, hourly HourlyStore, runs RunStore, orgs OrganizationResolver) *Collector {
	if cfg.LateWindow <= 0 {
		cfg.LateWindow = DefaultLateWindow
	}
	return &Collector{
		cfg: cfg, source: source, hourly: hourly, runs: runs, orgs: orgs,
		ledger: hourLedger{source: cfg.Source, meters: cfg.Meters, lateWindow: cfg.LateWindow, hourly: hourly, runs: runs},
	}
}

// CollectHour collects [hour, hour+1h). It returns nil only when the hour was
// collected fully; any other outcome is recorded in collector_runs and returned
// so the caller retries inside the window. On a failed fetch nothing is
// written: a missing hour is never replaced by zeros.
func (c *Collector) CollectHour(ctx context.Context, hour, now time.Time) error {
	usage, err := c.source.Interval(ctx, c.cfg.Meters, hour, hour.Add(time.Hour))
	if err != nil {
		return c.fail(ctx, hour, now, fmt.Errorf("fetch usage: %w", err))
	}

	if c.cfg.Retention != nil && len(usage.Retentions) > 0 {
		c.cfg.Retention.Observe(ctx, c.cfg.Source, usage.Retentions)
	}

	if err := c.checkUnits(usage.Values); err != nil {
		return c.fail(ctx, hour, now, err)
	}

	orgs, resolveErr := c.orgs.Resolve(ctx, distinctProjects(usage.Values))
	unresolved := resolveErr != nil || anyUnresolved(usage.Values, orgs)
	if unresolved && !c.ledger.settled(hour, now) {
		if resolveErr == nil {
			resolveErr = errors.New("project has no organization")
		}
		return c.fail(ctx, hour, now, fmt.Errorf("resolve organization: %w", resolveErr))
	}

	rows := make([]meteringrepo.HourlyRow, 0, len(usage.Values))
	for _, v := range usage.Values {
		rows = append(rows, hourlyRowFor(v, hour, orgs[v.ProjectID], now))
	}
	if err := c.hourly.Upsert(ctx, rows); err != nil {
		return c.fail(ctx, hour, now, fmt.Errorf("write usage: %w", err))
	}

	if err := c.recordClusters(ctx, hour, now, usage); err != nil {
		return c.fail(ctx, hour, now, err)
	}

	switch {
	case resolveErr != nil:
		return c.fail(ctx, hour, now, fmt.Errorf("resolve organization: %w", resolveErr))
	case unresolved:
		return c.fail(ctx, hour, now, errors.New("resolve organization: project has no organization"))
	case len(usage.PartialFailures) > 0:
		return c.fail(ctx, hour, now, partialFailureError(usage.PartialFailures))
	}
	return c.runs.Record(ctx, c.cfg.Source, hour, meteringrepo.RunOK, "", now)
}

func (c *Collector) checkUnits(values []IntervalValue) error {
	for _, v := range values {
		if want, ok := c.cfg.Units[v.Meter]; ok && v.Unit != want {
			return fmt.Errorf("%w: %s of project %s is in %q, want %q", ErrUnexpectedSourceResponse, v.Meter, v.ProjectID, v.Unit, want)
		}
	}
	return nil
}

// recordClusters writes the per-cluster runs of an answered hour: a cluster in
// partial_failures is failed (nothing of it was written); every other cluster
// that returned rows, or that had a failed run earlier in this hour, is ok.
// Clusters follow the source's own answer, so an added or removed cluster needs
// no configuration here.
func (c *Collector) recordClusters(ctx context.Context, hour, now time.Time, usage IntervalUsage) error {
	failed := make(map[string]bool, len(usage.PartialFailures))
	for _, f := range usage.PartialFailures {
		failed[f.ClusterID] = true
		if err := c.runs.Record(ctx, ClusterRunSource(c.cfg.Source, f.ClusterID), hour, meteringrepo.RunFailed, f.Reason, now); err != nil {
			return fmt.Errorf("record cluster run: %w", err)
		}
	}
	recovered, err := c.ledger.failedClusterSources(ctx, hour)
	if err != nil {
		return err
	}
	ok := map[string]bool{}
	for _, v := range usage.Values {
		ok[ClusterRunSource(c.cfg.Source, v.ClusterID)] = true
	}
	for _, source := range recovered {
		ok[source] = true
	}
	for source := range ok {
		if failed[strings.TrimPrefix(source, clusterRunPrefix(c.cfg.Source))] {
			continue
		}
		if err := c.runs.Record(ctx, source, hour, meteringrepo.RunOK, "", now); err != nil {
			return fmt.Errorf("record cluster run: %w", err)
		}
	}
	return nil
}

// hourlyRowFor builds the row for one value. org == "" means the Project was
// not resolved, which is only ever written after the late window: the row is
// stored as a gap (no quantity) under UnknownOrganization.
func hourlyRowFor(v IntervalValue, hour time.Time, org string, now time.Time) meteringrepo.HourlyRow {
	row := meteringrepo.HourlyRow{
		ProjectID: v.ProjectID, ClusterID: v.ClusterID, Service: v.Service, Meter: v.Meter,
		PeriodStart: hour, OrganizationID: org, Unit: v.Unit, CollectedAt: now,
	}
	if org == "" {
		row.OrganizationID = UnknownOrganization
		return row
	}
	q := decimal.NewFromFloat(v.Quantity)
	row.Quantity = &q
	row.Complete = true
	return row
}

func (c *Collector) fail(ctx context.Context, hour, now time.Time, cause error) error {
	return c.ledger.fail(ctx, hour, now, cause)
}

// Sync collects every unfinished hour in the horizon; see hourLedger.sync.
func (c *Collector) Sync(ctx context.Context, now time.Time, horizon time.Duration) error {
	return c.ledger.sync(ctx, now, horizon, c.CollectHour)
}

func partialFailureError(failures []PartialFailure) error {
	parts := make([]string, 0, len(failures))
	for _, f := range failures {
		parts = append(parts, fmt.Sprintf("cluster %s: %s", f.ClusterID, f.Reason))
	}
	return fmt.Errorf("partial failure: %s", strings.Join(parts, "; "))
}

func distinctProjects(values []IntervalValue) []string {
	seen := map[string]bool{}
	var ids []string
	for _, v := range values {
		if !seen[v.ProjectID] {
			seen[v.ProjectID] = true
			ids = append(ids, v.ProjectID)
		}
	}
	return ids
}

func anyUnresolved(values []IntervalValue, orgs map[string]string) bool {
	for _, v := range values {
		if orgs[v.ProjectID] == "" {
			return true
		}
	}
	return false
}

// hourLedger is the part of hourly collection shared by interval collection
// and snapshot roll-up: walking the hours that are not done yet, retrying them
// inside the late window and closing them with gap rows after it.
type hourLedger struct {
	source     string
	meters     []string
	lateWindow time.Duration
	hourly     HourlyStore
	runs       RunStore
}

// settled reports whether hour is past the late window at now, i.e. whatever
// is stored for it is final.
func (l *hourLedger) settled(hour, now time.Time) bool {
	return !now.Before(hour.Add(time.Hour + l.lateWindow))
}

func (l *hourLedger) failedClusterSources(ctx context.Context, hour time.Time) ([]string, error) {
	sources, err := l.runs.FailedSources(ctx, clusterRunPrefix(l.source), hour)
	if err != nil {
		return nil, fmt.Errorf("list failed cluster runs: %w", err)
	}
	return sources, nil
}

func (l *hourLedger) fail(ctx context.Context, hour, now time.Time, cause error) error {
	if err := l.runs.Record(ctx, l.source, hour, meteringrepo.RunFailed, cause.Error(), now); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// sync brings every hour in [floor(now-horizon), last finished hour] up to
// date, oldest first: an hour with an ok or gap run is left alone, anything
// else is collected. An hour that still cannot be collected once it is past the
// late window is closed with gap rows. A longer horizon is a backfill after a
// first start or a long outage. Per-hour failures are recorded in
// collector_runs and retried by the next Sync; only storage errors are
// returned.
func (l *hourLedger) sync(ctx context.Context, now time.Time, horizon time.Duration, collect func(ctx context.Context, hour, now time.Time) error) error {
	last := now.Truncate(time.Hour).Add(-time.Hour)
	for hour := now.Add(-horizon).Truncate(time.Hour); !hour.After(last); hour = hour.Add(time.Hour) {
		if err := l.syncHour(ctx, hour, now, collect); err != nil {
			return err
		}
	}
	if _, err := l.hourly.CloseBefore(ctx, now.Add(-l.lateWindow).Truncate(time.Hour), now); err != nil {
		return fmt.Errorf("close settled hours: %w", err)
	}
	return nil
}

func (l *hourLedger) syncHour(ctx context.Context, hour, now time.Time, collect func(ctx context.Context, hour, now time.Time) error) error {
	run, err := l.runs.Get(ctx, l.source, hour)
	switch {
	case err == nil && (run.Status == meteringrepo.RunOK || run.Status == meteringrepo.RunGap):
		return nil
	case err != nil && !errors.Is(err, meteringrepo.ErrNotFound):
		return fmt.Errorf("get collector run: %w", err)
	}
	collectErr := collect(ctx, hour, now)
	if collectErr == nil || !l.settled(hour, now) {
		return nil
	}
	return l.closeGap(ctx, hour, now, collectErr.Error())
}

// closeGap closes a settled hour that could not be collected fully. For each
// series present in the previous hour but absent from this one it writes a row
// with quantity NULL and complete=false (never 0), under the organization the
// series had then. Series that were written are left as they are.
func (l *hourLedger) closeGap(ctx context.Context, hour, now time.Time, reason string) error {
	prev, err := l.hourly.ListPeriod(ctx, hour.Add(-time.Hour), l.meters)
	if err != nil {
		return fmt.Errorf("list previous hour: %w", err)
	}
	cur, err := l.hourly.ListPeriod(ctx, hour, l.meters)
	if err != nil {
		return fmt.Errorf("list hour: %w", err)
	}
	have := make(map[seriesKey]bool, len(cur))
	for _, r := range cur {
		have[seriesOf(r)] = true
	}
	var gaps []meteringrepo.HourlyRow
	for _, r := range prev {
		if have[seriesOf(r)] {
			continue
		}
		gaps = append(gaps, meteringrepo.HourlyRow{
			ProjectID: r.ProjectID, ClusterID: r.ClusterID, Service: r.Service, Meter: r.Meter,
			PeriodStart: hour, OrganizationID: r.OrganizationID, Unit: r.Unit, CollectedAt: now,
		})
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i].ProjectID < gaps[j].ProjectID })
	if err := l.hourly.Upsert(ctx, gaps); err != nil {
		return fmt.Errorf("write gap rows: %w", err)
	}
	// The hour stays as it is for good, so a cluster that was still failing
	// is a gap too, not a failure that will be retried.
	failedClusters, err := l.failedClusterSources(ctx, hour)
	if err != nil {
		return err
	}
	for _, source := range failedClusters {
		if err := l.runs.Record(ctx, source, hour, meteringrepo.RunGap, reason, now); err != nil {
			return fmt.Errorf("close cluster run: %w", err)
		}
	}
	return l.runs.Record(ctx, l.source, hour, meteringrepo.RunGap, reason, now)
}

type seriesKey struct{ project, cluster, service, meter string }

func seriesOf(r meteringrepo.HourlyRow) seriesKey {
	return seriesKey{r.ProjectID, r.ClusterID, r.Service, r.Meter}
}
