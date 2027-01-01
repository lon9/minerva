package metering

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/meteringrepo"
)

const (
	testSource = "workloadobs"
	lateWindow = 3 * time.Hour
)

var testMeters = []string{"compute_cpu", "compute_memory"}

// fakeIntervalSource serves a per-hour answer; an hour without an entry is
// an empty (but successful) answer.
type fakeIntervalSource struct {
	byHour map[time.Time]IntervalUsage
	err    error
	calls  []time.Time
}

func (f *fakeIntervalSource) SupportedMeters(context.Context) (map[string]MeterKind, error) {
	return nil, errors.New("not used by the collector")
}

func (f *fakeIntervalSource) Snapshot(context.Context, []string) (Snapshot, error) {
	return Snapshot{}, errors.New("not used by the collector")
}

func (f *fakeIntervalSource) Interval(_ context.Context, _ []string, start, _ time.Time) (IntervalUsage, error) {
	f.calls = append(f.calls, start)
	if f.err != nil {
		return IntervalUsage{}, f.err
	}
	return f.byHour[start], nil
}

type rowKey struct {
	project, cluster, service, meter string
	period                           time.Time
}

func keyOf(r meteringrepo.HourlyRow) rowKey {
	return rowKey{r.ProjectID, r.ClusterID, r.Service, r.Meter, r.PeriodStart}
}

// fakeHourlyStore mirrors the repository's contract: closed rows are immutable.
type fakeHourlyStore struct {
	rows map[rowKey]meteringrepo.HourlyRow
}

func newFakeHourlyStore() *fakeHourlyStore {
	return &fakeHourlyStore{rows: map[rowKey]meteringrepo.HourlyRow{}}
}

func (s *fakeHourlyStore) Upsert(_ context.Context, rows []meteringrepo.HourlyRow) error {
	for _, r := range rows {
		if existing, ok := s.rows[keyOf(r)]; ok && existing.ClosedAt != nil {
			continue
		}
		s.rows[keyOf(r)] = r
	}
	return nil
}

func (s *fakeHourlyStore) ListPeriod(_ context.Context, periodStart time.Time, meters []string) ([]meteringrepo.HourlyRow, error) {
	var out []meteringrepo.HourlyRow
	for _, r := range s.rows {
		if r.PeriodStart.Equal(periodStart) && contains(meters, r.Meter) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProjectID < out[j].ProjectID })
	return out, nil
}

func (s *fakeHourlyStore) CloseBefore(_ context.Context, periodEnd, now time.Time) (int64, error) {
	var n int64
	for k, r := range s.rows {
		if r.ClosedAt == nil && r.PeriodStart.Before(periodEnd) {
			r.ClosedAt = &now
			s.rows[k] = r
			n++
		}
	}
	return n, nil
}

func contains(items []string, s string) bool {
	return slices.Contains(items, s)
}

// fakeRunStore keeps the runs of a source in runs (all tests use one source)
// and the per-cluster runs ("<source>/cluster:<id>") in clusterRuns.
type fakeRunStore struct {
	runs        map[time.Time]meteringrepo.CollectorRun
	clusterRuns map[string]meteringrepo.CollectorRun
}

func newFakeRunStore() *fakeRunStore {
	return &fakeRunStore{runs: map[time.Time]meteringrepo.CollectorRun{}, clusterRuns: map[string]meteringrepo.CollectorRun{}}
}

func clusterRunKey(source string, periodStart time.Time) string {
	return source + "@" + periodStart.String()
}

func (s *fakeRunStore) FailedSources(_ context.Context, prefix string, periodStart time.Time) ([]string, error) {
	var out []string
	for _, run := range s.clusterRuns {
		if strings.HasPrefix(run.Source, prefix) && run.PeriodStart.Equal(periodStart) && run.Status == meteringrepo.RunFailed {
			out = append(out, run.Source)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (s *fakeRunStore) Record(_ context.Context, source string, periodStart time.Time, status meteringrepo.RunStatus, lastError string, now time.Time) error {
	if strings.Contains(source, "/cluster:") {
		prev := s.clusterRuns[clusterRunKey(source, periodStart)]
		s.clusterRuns[clusterRunKey(source, periodStart)] = meteringrepo.CollectorRun{
			Source: source, PeriodStart: periodStart, Status: status,
			Attempts: prev.Attempts + 1, LastError: lastError, UpdatedAt: now,
		}
		return nil
	}
	run := s.runs[periodStart]
	s.runs[periodStart] = meteringrepo.CollectorRun{
		Source: source, PeriodStart: periodStart, Status: status,
		Attempts: run.Attempts + 1, LastError: lastError, UpdatedAt: now,
	}
	return nil
}

func (s *fakeRunStore) Get(_ context.Context, _ string, periodStart time.Time) (meteringrepo.CollectorRun, error) {
	run, ok := s.runs[periodStart]
	if !ok {
		return meteringrepo.CollectorRun{}, meteringrepo.ErrNotFound
	}
	return run, nil
}

type fakeOrgs struct {
	orgs map[string]string
	err  error
}

func (f fakeOrgs) Resolve(_ context.Context, projectIDs []string) (map[string]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, id := range projectIDs {
		if org, ok := f.orgs[id]; ok {
			out[id] = org
		}
	}
	return out, nil
}

type collectorFixture struct {
	source *fakeIntervalSource
	store  *fakeHourlyStore
	runs   *fakeRunStore
	orgs   fakeOrgs
}

func newFixture() *collectorFixture {
	return &collectorFixture{
		source: &fakeIntervalSource{byHour: map[time.Time]IntervalUsage{}},
		store:  newFakeHourlyStore(),
		runs:   newFakeRunStore(),
		orgs:   fakeOrgs{orgs: map[string]string{"p1": "org-a", "p2": "org-b"}},
	}
}

func (f *collectorFixture) collector() *Collector {
	return NewCollector(CollectorConfig{Source: testSource, Meters: testMeters, LateWindow: lateWindow},
		f.source, f.store, f.runs, f.orgs)
}

func usage(project, meter string, quantity float64) IntervalValue {
	return IntervalValue{ProjectID: project, ClusterID: "c1", Service: "application", Meter: meter, Quantity: quantity, Unit: "core-second"}
}

// base is a whole hour far enough in the past that it is outside the window
// when now is a day later and inside it when now is base+1h.
var base = time.Date(2026, 10, 22, 9, 0, 0, 0, time.UTC)

func TestCollectHour_WritesCompleteRowsWithTheOrganizationAtCollectionTime(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 720.5)}}
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	err := f.collector().CollectHour(context.Background(), base, now)

	// Assert
	require.NoError(t, err)
	rows, _ := f.store.ListPeriod(context.Background(), base, testMeters)
	require.Len(t, rows, 1)
	require.Equal(t, "org-a", rows[0].OrganizationID)
	require.True(t, rows[0].Complete)
	require.True(t, decimal.NewFromFloat(720.5).Equal(*rows[0].Quantity))
	require.Equal(t, "core-second", rows[0].Unit)
	require.Equal(t, meteringrepo.RunOK, f.runs.runs[base].Status)
}

func TestCollectHour_WritesNothingAndRecordsFailureWhenTheSourceIsUnreachable(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.err = errors.New("workloadobs unreachable")

	// Act
	err := f.collector().CollectHour(context.Background(), base, base.Add(time.Hour+5*time.Minute))

	// Assert
	require.Error(t, err)
	require.Empty(t, f.store.rows)
	require.Equal(t, meteringrepo.RunFailed, f.runs.runs[base].Status)
	require.Contains(t, f.runs.runs[base].LastError, "workloadobs unreachable")
}

func TestCollectHour_HoldsTheHourWhenAnOrganizationCannotBeResolvedInsideTheWindow(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10), usage("ghost", "compute_cpu", 5)}}
	now := base.Add(time.Hour + 5*time.Minute)

	// Act
	err := f.collector().CollectHour(context.Background(), base, now)

	// Assert: nothing is written for any project, so a retry rewrites it all.
	require.Error(t, err)
	require.Empty(t, f.store.rows)
	require.Equal(t, meteringrepo.RunFailed, f.runs.runs[base].Status)
}

func TestCollectHour_StoresUnknownOrganizationAsIncompleteOnceTheWindowHasPassed(t *testing.T) {
	// Arrange
	f := newFixture()
	f.orgs.err = errors.New("project service unreachable")
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10)}}
	now := base.Add(time.Hour + lateWindow)

	// Act
	err := f.collector().CollectHour(context.Background(), base, now)

	// Assert
	require.Error(t, err)
	rows, _ := f.store.ListPeriod(context.Background(), base, testMeters)
	require.Len(t, rows, 1)
	require.Equal(t, "unknown", rows[0].OrganizationID)
	require.False(t, rows[0].Complete)
	require.Nil(t, rows[0].Quantity)
}

func TestCollectHour_WritesHealthyClustersButStaysFailedOnAPartialFailure(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{
		Values:          []IntervalValue{usage("p1", "compute_cpu", 10)},
		PartialFailures: []PartialFailure{{ClusterID: "c2", Reason: "prometheus down"}},
	}

	// Act
	err := f.collector().CollectHour(context.Background(), base, base.Add(time.Hour+5*time.Minute))

	// Assert
	require.Error(t, err)
	require.Len(t, f.store.rows, 1)
	require.Equal(t, meteringrepo.RunFailed, f.runs.runs[base].Status)
	require.Contains(t, f.runs.runs[base].LastError, "c2")
}

func (f *collectorFixture) clusterRun(cluster string, hour time.Time) meteringrepo.CollectorRun {
	return f.runs.clusterRuns[clusterRunKey(ClusterRunSource(testSource, cluster), hour)]
}

func TestCollectHour_RecordsEachClusterRunSeparately(t *testing.T) {
	// Arrange: c1 answered, c2 did not
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{
		Values:          []IntervalValue{usage("p1", "compute_cpu", 10)},
		PartialFailures: []PartialFailure{{ClusterID: "c2", Reason: "prometheus down"}},
	}

	// Act
	err := f.collector().CollectHour(context.Background(), base, base.Add(time.Hour+5*time.Minute))

	// Assert
	require.Error(t, err)
	require.Equal(t, meteringrepo.RunOK, f.clusterRun("c1", base).Status)
	require.Equal(t, meteringrepo.RunFailed, f.clusterRun("c2", base).Status)
	require.Equal(t, "prometheus down", f.clusterRun("c2", base).LastError)
}

func TestCollectHour_MarksARecoveredClusterOKEvenWhenItHasNoUsage(t *testing.T) {
	// Arrange: c2 failed first, then answered with no rows (an idle cluster)
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{
		Values:          []IntervalValue{usage("p1", "compute_cpu", 10)},
		PartialFailures: []PartialFailure{{ClusterID: "c2", Reason: "down"}},
	}
	now := base.Add(time.Hour + 5*time.Minute)
	require.Error(t, f.collector().CollectHour(context.Background(), base, now))
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10)}}

	// Act
	err := f.collector().CollectHour(context.Background(), base, now.Add(10*time.Minute))

	// Assert
	require.NoError(t, err)
	require.Equal(t, meteringrepo.RunOK, f.clusterRun("c2", base).Status)
}

func TestSync_ClosesAClustersFailedRunAsGapWhenTheHourSettlesWithIt(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{
		Values:          []IntervalValue{usage("p1", "compute_cpu", 10)},
		PartialFailures: []PartialFailure{{ClusterID: "c2", Reason: "down"}},
	}
	now := base.Add(time.Hour + lateWindow + time.Minute)

	// Act
	require.NoError(t, f.collector().Sync(context.Background(), now, 6*time.Hour))

	// Assert
	require.Equal(t, meteringrepo.RunGap, f.runs.runs[base].Status)
	require.Equal(t, meteringrepo.RunGap, f.clusterRun("c2", base).Status)
	require.Equal(t, meteringrepo.RunOK, f.clusterRun("c1", base).Status)
}

func TestSync_CollectsOnlyHoursWithoutAnOKRunOldestFirst(t *testing.T) {
	// Arrange: now is 10:05, so the last finished hour is 09:00.
	f := newFixture()
	now := base.Add(time.Hour + 5*time.Minute)
	require.NoError(t, f.runs.Record(context.Background(), testSource, base.Add(-time.Hour), meteringrepo.RunOK, "", now))

	// Act
	err := f.collector().Sync(context.Background(), now, 2*time.Hour)

	// Assert: 07:00 is not asked for (outside the horizon), 08:00 is already ok.
	require.NoError(t, err)
	require.Equal(t, []time.Time{base}, f.source.calls)
}

func TestSync_ClosesTheHourWithGapRowsInsteadOfZerosWhenTheSourceStaysDownPastTheWindow(t *testing.T) {
	// Arrange: p1 and p2 had usage in the previous hour; this hour the source is down.
	f := newFixture()
	prev := base.Add(-time.Hour)
	f.source.byHour[prev] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10), usage("p2", "compute_cpu", 20)}}
	require.NoError(t, f.collector().CollectHour(context.Background(), prev, prev.Add(time.Hour+time.Minute)))
	f.source.err = errors.New("workloadobs unreachable")
	now := base.Add(time.Hour + lateWindow + time.Minute)

	// Act
	err := f.collector().Sync(context.Background(), now, 6*time.Hour)

	// Assert
	require.NoError(t, err)
	rows, _ := f.store.ListPeriod(context.Background(), base, testMeters)
	require.Len(t, rows, 2)
	for _, r := range rows {
		require.False(t, r.Complete, "project %s", r.ProjectID)
		require.Nil(t, r.Quantity, "a missing hour must never be stored as 0")
		require.NotNil(t, r.ClosedAt)
	}
	require.Equal(t, "org-a", rows[0].OrganizationID)
	require.Equal(t, meteringrepo.RunGap, f.runs.runs[base].Status)
}

func TestSync_DoesNotOverwriteHealthyRowsWhenClosingThePartiallyFailedHour(t *testing.T) {
	// Arrange: previous hour had p1+p2, this hour only p1 came back (partial failure).
	f := newFixture()
	prev := base.Add(-time.Hour)
	f.source.byHour[prev] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10), usage("p2", "compute_cpu", 20)}}
	f.source.byHour[base] = IntervalUsage{
		Values:          []IntervalValue{usage("p1", "compute_cpu", 11)},
		PartialFailures: []PartialFailure{{ClusterID: "c2", Reason: "down"}},
	}
	now := base.Add(time.Hour + lateWindow + time.Minute)

	// Act
	require.NoError(t, f.collector().Sync(context.Background(), now, 6*time.Hour))

	// Assert
	rows, _ := f.store.ListPeriod(context.Background(), base, testMeters)
	require.Len(t, rows, 2)
	require.True(t, rows[0].Complete)
	require.True(t, decimal.NewFromInt(11).Equal(*rows[0].Quantity))
	require.False(t, rows[1].Complete)
	require.Nil(t, rows[1].Quantity)
}

func TestSync_DoesNotAskTheSourceAgainForAnHourThatWasClosedWithGaps(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.err = errors.New("down")
	now := base.Add(time.Hour + lateWindow + time.Minute)
	require.NoError(t, f.collector().Sync(context.Background(), now, 5*time.Hour))
	calls := len(f.source.calls)

	// Act
	require.NoError(t, f.collector().Sync(context.Background(), now.Add(10*time.Minute), 5*time.Hour))

	// Assert: only hours that are not yet settled are asked again.
	for _, c := range f.source.calls[calls:] {
		require.False(t, c.Add(time.Hour+lateWindow).Before(now), "settled hour %s was asked again", c)
	}
}

func TestSync_ClosesRowsOnlyOnceTheyAreOutsideTheLateWindow(t *testing.T) {
	// Arrange
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10)}}

	// Act + Assert: inside the window the row stays rewritable.
	require.NoError(t, f.collector().Sync(context.Background(), base.Add(time.Hour+5*time.Minute), 2*time.Hour))
	rows, _ := f.store.ListPeriod(context.Background(), base, testMeters)
	require.Nil(t, rows[0].ClosedAt)

	// Past the window it is closed.
	require.NoError(t, f.collector().Sync(context.Background(), base.Add(time.Hour+lateWindow+time.Minute), 2*time.Hour))
	rows, _ = f.store.ListPeriod(context.Background(), base, testMeters)
	require.NotNil(t, rows[0].ClosedAt)
}

func TestSync_KeepsTheOrganizationOfAClosedHourWhenTheProjectMovesLater(t *testing.T) {
	// Arrange: p1 belongs to org-a while the hour is collected and closed.
	f := newFixture()
	f.source.byHour[base] = IntervalUsage{Values: []IntervalValue{usage("p1", "compute_cpu", 10)}}
	settledAt := base.Add(time.Hour + lateWindow + time.Minute)
	require.NoError(t, f.collector().Sync(context.Background(), settledAt, 5*time.Hour))

	// Act: the project moves to org-b and the same hour is collected again.
	f.orgs.orgs["p1"] = "org-b"
	require.NoError(t, f.collector().CollectHour(context.Background(), base, settledAt.Add(time.Hour)))

	// Assert
	rows, _ := f.store.ListPeriod(context.Background(), base, testMeters)
	require.Len(t, rows, 1)
	require.Equal(t, "org-a", rows[0].OrganizationID)
}
