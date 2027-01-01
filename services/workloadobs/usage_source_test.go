package workloadobs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

func TestPrometheus_queryVectorReturnsEverySeriesWithItsLabelsAtTheGivenTime(t *testing.T) {
	// Arrange
	transport, req, rawQuery := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[` +
			`{"metric":{"project_id":"p1","service":"application"},"value":[1790000000,"7200"]},` +
			`{"metric":{"project_id":"p2","service":"job"},"value":[1790000000,"NaN"]},` +
			`{"metric":{"project_id":"p3","service":"database"},"value":[1790000000,"1.5"]}]}}`))
	})
	at := time.Unix(1790000000, 0).UTC()

	// Act
	got, err := NewPrometheus(transport, testMetricsTarget).QueryVector(context.Background(), "c1", "up", at)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "/api/v1/namespaces/monitoring/services/prometheus:9090/proxy/api/v1/query", req.URL.Path)
	q, _ := url.ParseQuery(*rawQuery)
	require.Equal(t, "up", q.Get("query"))
	require.Equal(t, "1790000000", q.Get("time"))
	require.Equal(t, []VectorSample{
		{Labels: map[string]string{"project_id": "p1", "service": "application"}, Value: 7200},
		{Labels: map[string]string{"project_id": "p3", "service": "database"}, Value: 1.5},
	}, got, "a NaN sample is dropped")
}

func TestPrometheus_queryVectorErrorStatusIsUnavailable(t *testing.T) {
	// Arrange
	transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"error"}`))
	})

	// Act
	_, err := NewPrometheus(transport, testMetricsTarget).QueryVector(context.Background(), "c", "up", time.Now())

	// Assert
	require.ErrorIs(t, err, ErrBackendUnavailable)
}

// fakeVectors answers instant queries per cluster by recognising which of the
// fixed templates was sent.
type fakeVectors struct {
	mu        sync.Mutex
	queries   []string
	heartbeat map[string][]VectorSample // cluster -> heartbeat result
	cpu       map[string][]VectorSample
	memory    map[string][]VectorSample
	errs      map[string]error
	at        time.Time
	// retention is the retention.time in seconds per cluster; a cluster in
	// retentionErrs fails the lookup, one in neither has an unbounded retention.
	retention     map[string]int64
	retentionErrs map[string]error
}

func (f *fakeVectors) RetentionSeconds(_ context.Context, clusterID string) (int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.retentionErrs[clusterID]; err != nil {
		return 0, false, err
	}
	seconds, ok := f.retention[clusterID]
	return seconds, ok, nil
}

func (f *fakeVectors) QueryVector(_ context.Context, clusterID, promQL string, at time.Time) ([]VectorSample, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, promQL)
	f.at = at
	if err := f.errs[clusterID]; err != nil {
		return nil, err
	}
	switch {
	case strings.Contains(promQL, "paas:usage_rules_heartbeat"):
		return f.heartbeat[clusterID], nil
	case strings.Contains(promQL, "paas:project_cpu_requests_cores"):
		return f.cpu[clusterID], nil
	case strings.Contains(promQL, "paas:project_memory_requests_bytes"):
		return f.memory[clusterID], nil
	}
	return nil, fmt.Errorf("unexpected query %q", promQL)
}

func sample(value float64, kv ...string) VectorSample {
	labels := map[string]string{}
	for i := 0; i < len(kv); i += 2 {
		labels[kv[i]] = kv[i+1]
	}
	return VectorSample{Labels: labels, Value: value}
}

type staticClusters []string

func (s staticClusters) ClusterIDs() []string { return s }

var (
	usageStart = time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC)
	usageEnd   = usageStart.Add(time.Hour)
	// fullHeartbeat is every rule evaluation of the hour present.
	fullHeartbeat = []VectorSample{sample(float64(time.Hour / RuleEvaluationInterval))}
)

func interval(t *testing.T, src *ComputeUsageSource, meters ...string) *meteringv1.GetIntervalUsageResponse {
	t.Helper()
	resp, err := src.Interval(context.Background(), meters, usageStart, usageEnd, 0, "")
	require.NoError(t, err)
	return resp
}

func TestComputeUsageSource_declaresTheTwoComputeIntervalMeters(t *testing.T) {
	// Arrange
	src := NewComputeUsageSource(&fakeVectors{}, staticClusters{})

	// Act
	meters := src.SupportedMeters()

	// Assert
	require.Len(t, meters, 2)
	for _, m := range meters {
		require.Equal(t, meteringv1.MeterKind_METER_KIND_INTERVAL, m.GetKind())
	}
	require.Equal(t, "compute_cpu", meters[0].GetMeter())
	require.Equal(t, "compute_memory", meters[1].GetMeter())
}

func TestComputeUsageSource_Interval_returnsPerProjectAndServiceRowsTaggedWithTheCluster(t *testing.T) {
	// Arrange
	vectors := &fakeVectors{
		heartbeat: map[string][]VectorSample{"c1": fullHeartbeat},
		cpu: map[string][]VectorSample{"c1": {
			sample(7200, "project_id", "p1", "service", "application"),
			sample(360, "project_id", "p1", "service", "database"),
		}},
		memory: map[string][]VectorSample{"c1": {sample(1e12, "project_id", "p1", "service", "application")}},
	}
	src := NewComputeUsageSource(vectors, staticClusters{"c1"})

	// Act
	resp := interval(t, src, "compute_cpu", "compute_memory")

	// Assert
	require.Empty(t, resp.GetPartialFailures())
	type row struct {
		project, cluster, service, meter, unit string
		quantity                               float64
	}
	var got []row
	for _, v := range resp.GetValues() {
		got = append(got, row{v.GetProjectId(), v.GetClusterId(), v.GetService(), v.GetMeter(), v.GetUnit(), v.GetQuantity()})
	}
	require.Equal(t, []row{
		{"p1", "c1", "application", "compute_cpu", "core_seconds", 7200},
		{"p1", "c1", "database", "compute_cpu", "core_seconds", 360},
		{"p1", "c1", "application", "compute_memory", "byte_seconds", 1e12},
	}, got)
	require.True(t, usageEnd.Equal(vectors.at), "the window is evaluated ending at the period end")
}

func TestComputeUsageSource_Interval_onlyQueriesTheRequestedMeters(t *testing.T) {
	// Arrange
	vectors := &fakeVectors{heartbeat: map[string][]VectorSample{"c1": fullHeartbeat}}
	src := NewComputeUsageSource(vectors, staticClusters{"c1"})

	// Act
	interval(t, src, "compute_cpu")

	// Assert
	for _, q := range vectors.queries {
		require.NotContains(t, q, "memory")
	}
}

func TestComputeUsageSource_Interval_usesOneFixedTemplateWithOnlyNumbersInterpolated(t *testing.T) {
	// Arrange
	vectors := &fakeVectors{heartbeat: map[string][]VectorSample{"c1": fullHeartbeat}}
	src := NewComputeUsageSource(vectors, staticClusters{"c1"})

	// Act
	interval(t, src, "compute_cpu")

	// Assert: integration is sum_over_time * the rule interval, never avg_over_time * window.
	require.Contains(t, vectors.queries, "sum(sum_over_time(paas:usage_rules_heartbeat[3600s]))")
	require.Contains(t, vectors.queries, "sum by (project_id, service) (sum_over_time(paas:project_cpu_requests_cores[3600s])) * 30")
}

func TestComputeUsageSource_Interval_anUncoveredClusterIsAPartialFailureNotZero(t *testing.T) {
	cases := map[string][]VectorSample{
		"no heartbeat at all (Prometheus down or rules not loaded)": nil,
		"too few heartbeats (rule evaluation gaps)":                 {sample(float64(time.Hour/RuleEvaluationInterval) / 2)},
	}
	for name, heartbeat := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: the other cluster is healthy and must still be returned.
			vectors := &fakeVectors{
				heartbeat: map[string][]VectorSample{"down": heartbeat, "ok": fullHeartbeat},
				cpu: map[string][]VectorSample{
					"down": {sample(5, "project_id", "p1", "service", "application")},
					"ok":   {sample(9, "project_id", "p2", "service", "job")},
				},
			}
			src := NewComputeUsageSource(vectors, staticClusters{"down", "ok"})

			// Act
			resp := interval(t, src, "compute_cpu")

			// Assert
			require.Len(t, resp.GetPartialFailures(), 1)
			require.Equal(t, "down", resp.GetPartialFailures()[0].GetClusterId())
			require.Len(t, resp.GetValues(), 1, "a cluster that is not covered contributes no rows, not even the ones it has")
			require.Equal(t, "p2", resp.GetValues()[0].GetProjectId())
		})
	}
}

func TestComputeUsageSource_Interval_aCoveredClusterWithNoSeriesMeansZeroNotFailure(t *testing.T) {
	// Arrange: every Application is stopped, so the rule yields no series, but the rules ran.
	vectors := &fakeVectors{heartbeat: map[string][]VectorSample{"c1": fullHeartbeat}}
	src := NewComputeUsageSource(vectors, staticClusters{"c1"})

	// Act
	resp := interval(t, src, "compute_cpu", "compute_memory")

	// Assert
	require.Empty(t, resp.GetValues())
	require.Empty(t, resp.GetPartialFailures())
}

func TestComputeUsageSource_Interval_aFailingClusterDoesNotFailTheOthers(t *testing.T) {
	// Arrange
	vectors := &fakeVectors{
		heartbeat: map[string][]VectorSample{"ok": fullHeartbeat},
		cpu:       map[string][]VectorSample{"ok": {sample(9, "project_id", "p2", "service", "job")}},
		errs:      map[string]error{"broken": fmt.Errorf("%w: boom", ErrBackendUnavailable)},
	}
	src := NewComputeUsageSource(vectors, staticClusters{"broken", "ok"})

	// Act
	resp := interval(t, src, "compute_cpu")

	// Assert
	require.Len(t, resp.GetValues(), 1)
	require.Len(t, resp.GetPartialFailures(), 1)
	require.Equal(t, "broken", resp.GetPartialFailures()[0].GetClusterId())
	require.NotContains(t, resp.GetPartialFailures()[0].GetReason(), "boom", "the backend's detail can name internal addresses")
}

func TestComputeUsageSource_Interval_sameInputsGiveTheSameAnswer(t *testing.T) {
	// Arrange
	vectors := &fakeVectors{
		heartbeat: map[string][]VectorSample{"a": fullHeartbeat, "b": fullHeartbeat},
		cpu: map[string][]VectorSample{
			"a": {sample(1, "project_id", "p2", "service", "job"), sample(2, "project_id", "p1", "service", "job")},
			"b": {sample(3, "project_id", "p1", "service", "application")},
		},
	}
	src := NewComputeUsageSource(vectors, staticClusters{"b", "a"})

	// Act
	first := interval(t, src, "compute_cpu")
	second := interval(t, src, "compute_cpu")

	// Assert: rows are ordered, so repeated retrievals compare equal.
	require.Equal(t, len(first.GetValues()), len(second.GetValues()))
	for i := range first.GetValues() {
		require.Equal(t, first.GetValues()[i].String(), second.GetValues()[i].String())
	}
	require.Equal(t, "a", first.GetValues()[0].GetClusterId())
	require.Equal(t, "p1", first.GetValues()[0].GetProjectId())
}

func TestComputeUsageSource_Interval_rejectsAWindowItWillNotQuery(t *testing.T) {
	cases := map[string][2]time.Time{
		"shorter than a second": {usageStart, usageStart.Add(500 * time.Millisecond)},
		"longer than the cap":   {usageStart, usageStart.Add(MaxIntervalWindow + time.Second)},
	}
	for name, window := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			vectors := &fakeVectors{}
			src := NewComputeUsageSource(vectors, staticClusters{"c1"})

			// Act
			_, err := src.Interval(context.Background(), []string{"compute_cpu"}, window[0], window[1], 0, "")

			// Assert
			require.Error(t, err)
			require.Empty(t, vectors.queries)
		})
	}
}

func TestComputeUsageSource_Snapshot_isNotSupported(t *testing.T) {
	// Arrange
	src := NewComputeUsageSource(&fakeVectors{}, staticClusters{})

	// Act
	_, err := src.Snapshot(context.Background(), []string{"compute_cpu"}, 0, "")

	// Assert
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrBackendUnavailable))
}

func TestRuleEvaluationInterval_isThirtySeconds(t *testing.T) {
	// The recording rule group's interval and the PromQL multiplier must be this same value
	// (deploy/helm/prometheus/rules/project-usage-rules.yml); changing it needs both.
	require.Equal(t, 30*time.Second, RuleEvaluationInterval)
}

func TestPrometheus_RetentionSecondsReadsTheTimeFlagFromTheFlagsEndpoint(t *testing.T) {
	cases := []struct {
		name, time, size string
		want             int64
		wantOK           bool
	}{
		{"hours (the dev cluster)", "2h", "0B", 7200, true},
		{"days", "15d", "0B", 15 * 86400, true},
		{"combined units", "1w2d", "0B", 9 * 86400, true},
		{"years", "1y", "0B", 365 * 86400, true},
		{"unset time and size is the 15d default", "0s", "0B", 15 * 86400, true},
		{"empty time and size is the 15d default", "", "", 15 * 86400, true},
		{"size-only retention has no time bound", "0s", "10GB", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			transport, req, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, `{"status":"success","data":{"storage.tsdb.retention.time":%q,"storage.tsdb.retention.size":%q}}`, tc.time, tc.size)
			})

			// Act
			got, ok, err := NewPrometheus(transport, testMetricsTarget).RetentionSeconds(context.Background(), "c1")

			// Assert
			require.NoError(t, err)
			require.Equal(t, "/api/v1/namespaces/monitoring/services/prometheus:9090/proxy/api/v1/status/flags", req.URL.Path)
			require.Equal(t, tc.wantOK, ok)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestPrometheus_RetentionSecondsRejectsAnUnparsableOrFailedAnswer(t *testing.T) {
	for name, body := range map[string]string{
		"error status":   `{"status":"error"}`,
		"garbage":        `nope`,
		"bad duration":   `{"status":"success","data":{"storage.tsdb.retention.time":"soon"}}`,
		"negative style": `{"status":"success","data":{"storage.tsdb.retention.time":"-1d"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			transport, _, _ := newFakeAPIServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })

			// Act
			_, _, err := NewPrometheus(transport, testMetricsTarget).RetentionSeconds(context.Background(), "c1")

			// Assert
			require.ErrorIs(t, err, ErrBackendUnavailable)
		})
	}
}

func TestComputeUsageSource_Interval_reportsEachClustersRetentionAndSurvivesALookupFailure(t *testing.T) {
	// Arrange: c1 has 2h, c2's lookup fails, c3 has no time bound
	vectors := &fakeVectors{
		heartbeat:     map[string][]VectorSample{"c1": fullHeartbeat, "c2": fullHeartbeat, "c3": fullHeartbeat},
		retention:     map[string]int64{"c1": 7200},
		retentionErrs: map[string]error{"c2": errors.New("flags unreachable")},
	}
	src := NewComputeUsageSource(vectors, staticClusters{"c1", "c2", "c3"})

	// Act
	resp := interval(t, src, "compute_cpu")

	// Assert
	require.Empty(t, resp.GetPartialFailures(), "a retention lookup failure must not fail the usage answer")
	require.Len(t, resp.GetClusterRetentions(), 1)
	require.Equal(t, "c1", resp.GetClusterRetentions()[0].GetClusterId())
	require.Equal(t, int64(7200), resp.GetClusterRetentions()[0].GetRetentionSeconds())
}
