package workloadobs_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/kubeclient"
	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/proto/paas/workloadobs/v1/workloadobsv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/workloadobs"
)

const (
	envID = "0198f1a2-7b3c-7d4e-8f50-123456789abc"
	appID = "0198f1a2-7b3c-7d4e-8f50-aaaaaaaaaaaa"
	projA = "project-a"
)

var now = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

type fakeLogs struct {
	mu        sync.Mutex
	lines     []workloadobs.LogLine
	tail      []workloadobs.LogLine
	err       error
	queries   []workloadobs.LogQuery
	tails     []string
	clusters  []string
	tailBlock bool
	lookbacks []time.Duration
}

func (f *fakeLogs) Query(_ context.Context, clusterID string, q workloadobs.LogQuery) ([]workloadobs.LogLine, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	f.clusters = append(f.clusters, clusterID)
	return f.lines, f.err
}

func (f *fakeLogs) Tail(ctx context.Context, clusterID string, filter string, lookback time.Duration, emit func(workloadobs.LogLine) error) error {
	f.mu.Lock()
	f.lookbacks = append(f.lookbacks, lookback)
	f.tails = append(f.tails, filter)
	f.clusters = append(f.clusters, clusterID)
	tail, block := f.tail, f.tailBlock
	f.mu.Unlock()
	for _, l := range tail {
		if err := emit(l); err != nil {
			return err
		}
	}
	if block {
		<-ctx.Done()
	}
	return f.err
}

type fakeMetrics struct {
	points  []workloadobs.MetricPoint
	err     error
	queries []string
	steps   []time.Duration
	cluster string
}

func (f *fakeMetrics) QueryRange(_ context.Context, clusterID, promQL string, _, _ time.Time, step time.Duration) ([]workloadobs.MetricPoint, error) {
	f.queries = append(f.queries, promQL)
	f.steps = append(f.steps, step)
	f.cluster = clusterID
	return f.points, f.err
}

type harness struct {
	client  workloadobsv1connect.WorkloadObservabilityServiceClient
	authz   *authztest.FakePermissionChecker
	logs    *fakeLogs
	metrics *fakeMetrics
	lookups *[]string
}

// lookup knows one Environment: envID in projA, on cluster c2.
func lookup(calls *[]string) kubeclient.EnvironmentClusterLookup {
	return func(_ context.Context, projectID, environmentID string) (string, error) {
		*calls = append(*calls, projectID+"/"+environmentID)
		if projectID == projA && environmentID == envID {
			return "c2", nil
		}
		return "", kubeclient.ErrScopeNotFound
	}
}

func newHarness(t *testing.T, opts ...workloadobs.ServerOption) *harness {
	t.Helper()
	h := &harness{authz: authztest.NewAllowAllPermissionChecker(), logs: &fakeLogs{}, metrics: &fakeMetrics{}, lookups: new([]string)}
	opts = append([]workloadobs.ServerOption{workloadobs.WithClock(func() time.Time { return now })}, opts...)
	server := workloadobs.NewServer(h.authz, lookup(h.lookups), h.logs, h.metrics, opts...)
	rpc := connect.NewServer()
	workloadobsv1connect.RegisterWorkloadObservabilityServiceHandler(rpc, server)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	// HTTP/2: over HTTP/1.1 a Connect server-stream client blocks sending the
	// request until the handler responds, which a blocked follow never does.
	ts := httptest.NewUnstartedServer(mux)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	h.client = workloadobsv1connect.NewWorkloadObservabilityServiceClient(connect.NewClient(connecthttp.NewTransport(ts.Client(), ts.URL,
		connecthttp.WithReadMaxBytes(0),
	), callerHeaders))
	return h
}

// callerHeaders stands in for Traefik's ForwardAuth, which sets the caller. It
// is a client interceptor: over a real transport the request headers of a call
// are the client's.
func callerHeaders(next connect.ClientFunc) connect.ClientFunc {
	return func(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
		info, ok := connect.CallInfoForClientContext(ctx)
		if !ok {
			ctx, info = connect.NewClientContext(ctx)
		}
		setCaller(info.RequestHeader())
		return next(ctx, spec)
	}
}

func setCaller(h interface{ Set(key, value string) }) {
	h.Set(forwardauth.HeaderPrincipalType, "user")
	h.Set(forwardauth.HeaderPrincipalID, "user-1")
}

func logsRequest() *workloadobsv1.GetWorkloadLogsRequest {
	return &workloadobsv1.GetWorkloadLogsRequest{
		ProjectId: projA, EnvironmentId: envID,
		WorkloadKind: workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION, WorkloadId: appID,
	}
}

func metricsRequest() *workloadobsv1.GetWorkloadMetricsRequest {
	return &workloadobsv1.GetWorkloadMetricsRequest{
		ProjectId: projA, EnvironmentId: envID,
		WorkloadKind: workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION, WorkloadId: appID,
		Metric:    workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE,
		StartTime: timestamppb.New(now.Add(-time.Hour)), EndTime: timestamppb.New(now), StepSeconds: 60,
	}
}

// collectLogs drains a GetWorkloadLogs stream.
func collectLogs(ctx context.Context, h *harness, req *workloadobsv1.GetWorkloadLogsRequest) ([]*workloadobsv1.LogEntry, error) {
	stream, err := h.client.GetWorkloadLogs(ctx, req)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var out []*workloadobsv1.LogEntry
	var streamErr error
	for {
		msg, err := stream.Receive()
		if err != nil {
			streamErr = err
			break
		}
		out = append(out, msg)
	}
	if errors.Is(streamErr, io.EOF) {
		streamErr = nil
	}
	return out, streamErr
}

func TestGetWorkloadLogs_returnsTheLinesOfTheEnvironmentsClusterWithAPinnedFilter(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.lines = []workloadobs.LogLine{{Time: now.Add(-time.Minute), Pod: "api-1", Container: "app", Message: "hello"}}

	// Act
	entries, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "hello", entries[0].GetMessage())
	require.Equal(t, "api-1", entries[0].GetPod())
	require.Equal(t, "app", entries[0].GetContainer())
	require.Equal(t, now.Add(-time.Minute), entries[0].GetTime().AsTime())
	require.Equal(t, []string{"c2"}, h.logs.clusters)
	require.Equal(t, `namespace:="env-`+envID+`" workload_kind:="application" workload_id:="`+appID+`"`, h.logs.queries[0].Filter)
	require.Equal(t, 100, h.logs.queries[0].Limit)
	require.Equal(t, now, h.logs.queries[0].End)
	require.Equal(t, now.Add(-time.Hour), h.logs.queries[0].Start)
	require.Equal(t, projA, h.authz.GotProjectID)
	require.Equal(t, "workloadobs.logs.read", h.authz.GotPermissionKey)
}

func TestGetWorkloadLogs_anEnvironmentOfAnotherProjectIsRefusedWithoutReadingLogs(t *testing.T) {
	// Arrange
	h := newHarness(t)
	req := logsRequest()
	req.EnvironmentId = "0198f1a2-7b3c-7d4e-8f50-bbbbbbbbbbbb" // exists, but not in projA

	// Act
	_, err := collectLogs(context.Background(), h, req)

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	require.Empty(t, h.logs.queries)
	require.Empty(t, h.logs.tails)
}

func TestGetWorkloadLogs_deniesBeforeTouchingTheEnvironmentOrTheBackend(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.authz.Allowed = false

	// Act
	_, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, *h.lookups, "an unauthorised caller must not learn which environments exist")
	require.Empty(t, h.logs.queries)
}

func TestGetWorkloadLogs_failsClosedWhenTheAuthzCheckFails(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.authz.Err = errors.New("authz down")

	// Act
	_, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, h.logs.queries)
}

func TestGetWorkloadLogs_rejectsInvalidArgumentsBeforeTheBackend(t *testing.T) {
	cases := map[string]func(*workloadobsv1.GetWorkloadLogsRequest){
		"unspecified kind": func(r *workloadobsv1.GetWorkloadLogsRequest) { r.WorkloadKind = 0 },
		"bad workload id":  func(r *workloadobsv1.GetWorkloadLogsRequest) { r.WorkloadId = `a" or 1` },
		"bad pod":          func(r *workloadobsv1.GetWorkloadLogsRequest) { r.Pod = "Not A Pod" },
		"range too wide": func(r *workloadobsv1.GetWorkloadLogsRequest) {
			r.StartTime = timestamppb.New(now.Add(-48 * time.Hour))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness(t)
			req := logsRequest()
			mutate(req)

			// Act
			_, err := collectLogs(context.Background(), h, req)

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Empty(t, h.logs.queries)
		})
	}
}

func TestGetWorkloadLogs_clampsTheLimitToTheMaximum(t *testing.T) {
	// Arrange
	h := newHarness(t)
	req := logsRequest()
	req.Limit = 5_000_000

	// Act
	_, err := collectLogs(context.Background(), h, req)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1000, h.logs.queries[0].Limit)
}

func TestGetWorkloadLogs_aBackendOutageIsUnavailableWithoutLeakingDetail(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.err = errors.Join(workloadobs.ErrBackendUnavailable, errors.New("dial tcp 10.0.0.7:6443: refused"))

	// Act
	_, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "10.0.0.7")
}

func TestGetWorkloadLogs_followSendsHistoryThenOnlyLinesNotAlreadySent(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.lines = []workloadobs.LogLine{{Time: now.Add(-time.Second), Message: "history"}}
	h.logs.tail = []workloadobs.LogLine{
		{Time: now.Add(-time.Second), Message: "history"},
		{Time: now.Add(time.Second), Message: "new"},
	}
	req := logsRequest()
	req.Follow = true

	// Act
	entries, err := collectLogs(context.Background(), h, req)

	// Assert
	require.NoError(t, err)
	require.Len(t, entries, 2)
	require.Equal(t, "history", entries[0].GetMessage())
	require.Equal(t, "new", entries[1].GetMessage())
	require.Equal(t, h.logs.queries[0].Filter, h.logs.tails[0])
}

// A line written just before the history read may be ingested only after it: the tail reads
// that window again, and only what the history already sent is left out.
func TestGetWorkloadLogs_followSendsLinesIngestedAfterTheHistoryRead(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.lines = []workloadobs.LogLine{{Time: now.Add(-3 * time.Second), Pod: "p", Message: "tick"}}
	h.logs.tail = []workloadobs.LogLine{
		{Time: now.Add(-3 * time.Second), Pod: "p", Message: "tick"},
		{Time: now.Add(-2 * time.Second), Pod: "p", Message: "late"},
		{Time: now.Add(-time.Second), Pod: "p", Message: "tick"},
		{Time: now.Add(-time.Hour), Pod: "p", Message: "long ago"},
	}
	req := logsRequest()
	req.Follow = true

	// Act
	entries, err := collectLogs(context.Background(), h, req)

	// Assert
	require.NoError(t, err)
	var got []string
	for _, e := range entries {
		got = append(got, e.GetMessage())
	}
	require.Equal(t, []string{"tick", "late", "tick"}, got)
	require.Equal(t, []time.Duration{30 * time.Second}, h.logs.lookbacks)
}

// A history cut at its limit must not come back through the tail.
func TestGetWorkloadLogs_followDoesNotReadBehindATruncatedHistory(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.lines = []workloadobs.LogLine{{Time: now.Add(-2 * time.Second), Message: "newest"}}
	h.logs.tail = []workloadobs.LogLine{{Time: now.Add(-5 * time.Second), Message: "over the limit"}}
	req := logsRequest()
	req.Follow = true
	req.Limit = 1

	// Act
	entries, err := collectLogs(context.Background(), h, req)

	// Assert
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, []time.Duration{2 * time.Second}, h.logs.lookbacks)
}

// A follow that is opened again asks from its last line, which a quiet workload
// may have written longer ago than one read may span.
func TestGetWorkloadLogs_followReadsFromTheMaximumRangeBackForAnOlderStart(t *testing.T) {
	// Arrange
	h := newHarness(t)
	req := logsRequest()
	req.Follow = true
	req.StartTime = timestamppb.New(now.Add(-48 * time.Hour))

	// Act
	_, err := collectLogs(context.Background(), h, req)

	// Assert
	require.NoError(t, err)
	require.Equal(t, now.Add(-24*time.Hour), h.logs.queries[0].Start)
}

func TestGetWorkloadLogs_followEndsAfterTheMaximumDuration(t *testing.T) {
	// Arrange
	limits := workloadobs.DefaultLimits()
	limits.FollowMaxDuration = 50 * time.Millisecond
	h := newHarness(t, workloadobs.WithLimits(limits))
	h.logs.tailBlock = true
	req := logsRequest()
	req.Follow = true

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := collectLogs(ctx, h, req)

	// Assert
	require.NoError(t, err, "the stream ends cleanly at the limit")
	require.NoError(t, ctx.Err(), "and before the client gave up")
}

func TestGetWorkloadLogs_followIsCappedPerProject(t *testing.T) {
	// Arrange
	limits := workloadobs.DefaultLimits()
	limits.FollowPerProject = 1
	h := newHarness(t, workloadobs.WithLimits(limits))
	h.logs.tailBlock = true
	req := logsRequest()
	req.Follow = true
	ctx, cancel := context.WithCancel(context.Background())
	firstDone := make(chan struct{})
	// The first stream has no lines to send, so the client call does not return
	// until the stream ends; run it aside.
	go func() {
		defer close(firstDone)
		_, _ = collectLogs(ctx, h, req)
	}()
	defer func() {
		cancel()
		<-firstDone
	}()
	require.Eventually(t, func() bool {
		h.logs.mu.Lock()
		defer h.logs.mu.Unlock()
		return len(h.logs.tails) == 1
	}, 2*time.Second, 5*time.Millisecond)

	// Act
	_, err := collectLogs(context.Background(), h, req)

	// Assert
	require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
}

func TestGetWorkloadMetrics_returnsThePointsOfTheFixedQuery(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.metrics.points = []workloadobs.MetricPoint{{Time: now.Add(-time.Minute), Value: 3.5}}

	// Act
	resp, err := h.client.GetWorkloadMetrics(context.Background(), metricsRequest())

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetPoints(), 1)
	require.Equal(t, 3.5, resp.GetPoints()[0].GetValue())
	require.Equal(t, now.Add(-time.Minute), resp.GetPoints()[0].GetTime().AsTime())
	require.Equal(t, "c2", h.metrics.cluster)
	require.Contains(t, h.metrics.queries[0], "env-"+envID+"-"+appID+"-")
	require.Equal(t, time.Minute, h.metrics.steps[0])
	require.Equal(t, "workloadobs.metrics.read", h.authz.GotPermissionKey)
}

func TestGetWorkloadMetrics_anEnvironmentOfAnotherProjectIsRefused(t *testing.T) {
	// Arrange
	h := newHarness(t)
	req := metricsRequest()
	req.ProjectId = "project-b"

	// Act
	_, err := h.client.GetWorkloadMetrics(context.Background(), req)

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	require.Empty(t, h.metrics.queries)
}

func TestGetWorkloadMetrics_deniesWithoutTheMetricsPermission(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.authz.Allowed = false

	// Act
	_, err := h.client.GetWorkloadMetrics(context.Background(), metricsRequest())

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, *h.lookups)
	require.Empty(t, h.metrics.queries)
}

// A Job has logs but no fixed metric series; it must not read an Application's.
func TestGetWorkloadMetrics_aJobHasNoMetrics(t *testing.T) {
	// Arrange
	h := newHarness(t)

	// Act
	_, err := h.client.GetWorkloadMetrics(context.Background(), &workloadobsv1.GetWorkloadMetricsRequest{
		ProjectId: projA, EnvironmentId: envID, WorkloadKind: workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB, WorkloadId: appID,
		Metric:    workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE,
		StartTime: timestamppb.New(now.Add(-time.Hour)), EndTime: timestamppb.New(now),
	})

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Empty(t, h.metrics.queries)
}

func TestGetWorkloadMetrics_rejectsAnUnspecifiedMetricAndAnOutOfBoundsRange(t *testing.T) {
	cases := map[string]func(*workloadobsv1.GetWorkloadMetricsRequest){
		"unspecified metric": func(r *workloadobsv1.GetWorkloadMetricsRequest) { r.Metric = 0 },
		"step below minimum": func(r *workloadobsv1.GetWorkloadMetricsRequest) { r.StepSeconds = 1 },
		"range too wide": func(r *workloadobsv1.GetWorkloadMetricsRequest) {
			r.StartTime = timestamppb.New(now.Add(-8 * 24 * time.Hour))
		},
		"missing start": func(r *workloadobsv1.GetWorkloadMetricsRequest) { r.StartTime = nil },
		"missing end":   func(r *workloadobsv1.GetWorkloadMetricsRequest) { r.EndTime = nil },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness(t)
			req := metricsRequest()
			mutate(req)

			// Act
			_, err := h.client.GetWorkloadMetrics(context.Background(), req)

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Empty(t, h.metrics.queries)
		})
	}
}

func TestGetWorkloadMetrics_aBackendOutageIsUnavailable(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.metrics.err = workloadobs.ErrBackendUnavailable

	// Act
	_, err := h.client.GetWorkloadMetrics(context.Background(), metricsRequest())

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestGetWorkloadLogs_followEndsPromptlyWhenTheServerShutsDown(t *testing.T) {
	// Arrange
	shutdown, stop := context.WithCancel(context.Background())
	h := newHarness(t, workloadobs.WithShutdownContext(shutdown))
	h.logs.tailBlock = true
	req := logsRequest()
	req.Follow = true
	done := make(chan error, 1)
	go func() {
		_, err := collectLogs(context.Background(), h, req)
		done <- err
	}()
	require.Eventually(t, func() bool {
		h.logs.mu.Lock()
		defer h.logs.mu.Unlock()
		return len(h.logs.tails) == 1
	}, 2*time.Second, 5*time.Millisecond)

	// Act
	stop()

	// Assert
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("the follow stream outlived the shutdown signal, so the HTTP drain would wait for it")
	}
}

func TestGetWorkloadLogs_aCancelledBackendCallIsCanceledNotUnavailable(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.err = context.Canceled

	// Act
	_, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.Equal(t, connect.CodeCanceled, connect.CodeOf(err))
}

// fakeVerifier knows one workload: appID (an Application) in envID of projA.
type fakeVerifier struct {
	calls []string
	err   error
}

func (f *fakeVerifier) VerifyWorkload(_ context.Context, projectID, environmentID string, kind workloadobsv1.WorkloadKind, workloadID string) error {
	f.calls = append(f.calls, projectID+"/"+environmentID+"/"+kind.String()+"/"+workloadID)
	if f.err != nil {
		return f.err
	}
	if workloadID != appID {
		return workloadobs.ErrWorkloadNotFound
	}
	return nil
}

func TestGetWorkloadLogs_anUnknownWorkloadIsNotFoundWithoutReadingLogs(t *testing.T) {
	// Arrange
	v := &fakeVerifier{}
	h := newHarness(t, workloadobs.WithWorkloadVerifier(v))
	req := logsRequest()
	req.WorkloadId = "0198f1a2-7b3c-7d4e-8f50-cccccccccccc"

	// Act
	_, err := collectLogs(context.Background(), h, req)

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	require.Empty(t, h.logs.queries)
	require.Len(t, v.calls, 1)
}

func TestGetWorkloadLogs_aKnownWorkloadIsRead(t *testing.T) {
	// Arrange
	h := newHarness(t, workloadobs.WithWorkloadVerifier(&fakeVerifier{}))

	// Act
	_, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.NoError(t, err)
	require.Len(t, h.logs.queries, 1)
}

func TestGetWorkloadLogs_aVerifierOutageIsNotMistakenForNotFound(t *testing.T) {
	// Arrange
	h := newHarness(t, workloadobs.WithWorkloadVerifier(&fakeVerifier{err: errors.New("dial: refused")}))

	// Act
	_, err := collectLogs(context.Background(), h, logsRequest())

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	require.Empty(t, h.logs.queries)
}

func TestGetWorkloadMetrics_anUnknownWorkloadIsNotFound(t *testing.T) {
	// Arrange
	h := newHarness(t, workloadobs.WithWorkloadVerifier(&fakeVerifier{}))
	req := metricsRequest()
	req.WorkloadId = "0198f1a2-7b3c-7d4e-8f50-cccccccccccc"

	// Act
	_, err := h.client.GetWorkloadMetrics(context.Background(), req)

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	require.Empty(t, h.metrics.queries)
}

// A stream is authenticated only when it opens, so it ends with the token that
// opened it (ADR-0139), and says so: unlike the end at FollowMaxDuration, the
// client is expected to follow again.
func TestGetWorkloadLogs_followEndsWhenTheCallersTokenExpires(t *testing.T) {
	// Arrange: {"exp":...} of one second after the harness's requests are made.
	h := newHarness(t)
	h.logs.tailBlock = true
	req := logsRequest()
	req.Follow = true
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("Authorization", bearerExpiringAt(time.Now().Add(2*time.Second)))

	// Act
	_, err := collectLogs(ctx, h, req)

	// Assert
	require.Equal(t, connect.CodeDeadlineExceeded, connect.CodeOf(err))
	require.NoError(t, ctx.Err(), "the server ended it, not the client")
}

func bearerExpiringAt(exp time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d}`, exp.Unix()))
	return "Bearer e30." + payload + ".sig"
}
