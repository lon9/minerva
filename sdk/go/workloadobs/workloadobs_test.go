package workloadobs_test

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/sdk/go/workloadobs"
)

type mockServer struct {
	workloadobsv1.UnimplementedWorkloadObservabilityServiceServer
	queryLogs  func(context.Context, *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error)
	getLogs    func(*workloadobsv1.GetWorkloadLogsRequest, workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error
	getMetrics func(context.Context, *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error)
}

func (m *mockServer) GetWorkloadLogs(req *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
	return m.getLogs(req, stream)
}

func (m *mockServer) QueryWorkloadLogs(ctx context.Context, req *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
	return m.queryLogs(ctx, req)
}

func (m *mockServer) GetWorkloadMetrics(ctx context.Context, req *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error) {
	return m.getMetrics(ctx, req)
}

var testWorkload = workloadobs.Workload{
	ProjectID:     "proj-1",
	EnvironmentID: "env-1",
	Kind:          workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION,
	ID:            "app-1",
}

func TestQueryWorkloadLogs_SendsWorkloadAndOptionsAndReturnsEntries(t *testing.T) {
	// Arrange
	var got *workloadobsv1.QueryWorkloadLogsRequest
	mock := &mockServer{queryLogs: func(_ context.Context, req *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
		got = req
		return &workloadobsv1.QueryWorkloadLogsResponse{Entries: []*workloadobsv1.LogEntry{{Message: "a"}, {Message: "b"}}}, nil
	}}
	client := newTestClient(t, mock)
	start := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)

	// Act
	entries, err := client.QueryWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{
		Start: start, Limit: 50, Pod: "p", Container: "app", Contains: "boom",
	})

	// Assert
	if err != nil {
		t.Fatalf("QueryWorkloadLogs: %v", err)
	}
	if len(entries) != 2 || entries[0].Message != "a" || entries[1].Message != "b" {
		t.Fatalf("entries = %v, want [a b]", entries)
	}
	if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || got.WorkloadId != "app-1" ||
		got.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION {
		t.Errorf("workload fields = %v", got)
	}
	if got.Limit != 50 || got.Pod != "p" || got.Container != "app" || got.Contains != "boom" {
		t.Errorf("options = %v", got)
	}
	if !got.StartTime.AsTime().Equal(start) || got.EndTime != nil {
		t.Errorf("start = %v end = %v, want start set and end nil", got.StartTime, got.EndTime)
	}
}

func TestQueryWorkloadLogs_RejectsFollowWithoutCallingTheServer(t *testing.T) {
	// Arrange
	called := false
	mock := &mockServer{queryLogs: func(context.Context, *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
		called = true
		return &workloadobsv1.QueryWorkloadLogsResponse{}, nil
	}}
	client := newTestClient(t, mock)

	// Act
	_, err := client.QueryWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{Follow: true})

	// Assert
	if err == nil || called {
		t.Fatalf("err = %v, called = %v; want an error and no RPC", err, called)
	}
}

func TestQueryWorkloadLogs_PropagatesServerError(t *testing.T) {
	// Arrange
	mock := &mockServer{queryLogs: func(context.Context, *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
		return nil, status.Error(codes.NotFound, "no such environment")
	}}
	client := newTestClient(t, mock)

	// Act
	_, err := client.QueryWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{})

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Fatalf("code = %v, want NotFound (err=%v)", status.Code(err), err)
	}
}

func TestGetWorkloadLogs_SendsWorkloadAndOptionsAndYieldsEntries(t *testing.T) {
	// Arrange
	var got *workloadobsv1.GetWorkloadLogsRequest
	mock := &mockServer{getLogs: func(req *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
		got = req
		for _, m := range []string{"a", "b"} {
			if err := stream.Send(&workloadobsv1.LogEntry{Message: m, Pod: "p"}); err != nil {
				return err
			}
		}
		return nil
	}}
	client := newTestClient(t, mock)
	start := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)

	// Act
	var msgs []string
	for e, err := range client.GetWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{
		Start: start, Limit: 50, Pod: "p", Container: "app", Contains: "boom",
	}) {
		if err != nil {
			t.Fatalf("GetWorkloadLogs: %v", err)
		}
		msgs = append(msgs, e.Message)
	}

	// Assert
	if len(msgs) != 2 || msgs[0] != "a" || msgs[1] != "b" {
		t.Fatalf("messages = %v, want [a b]", msgs)
	}
	if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || got.WorkloadId != "app-1" ||
		got.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION {
		t.Errorf("workload fields = %v", got)
	}
	if got.Limit != 50 || got.Pod != "p" || got.Container != "app" || got.Contains != "boom" || got.Follow {
		t.Errorf("options = %v", got)
	}
	if !got.StartTime.AsTime().Equal(start) {
		t.Errorf("start = %v, want %v", got.StartTime.AsTime(), start)
	}
	if got.EndTime != nil {
		t.Errorf("end = %v, want nil when zero", got.EndTime)
	}
}

func TestGetWorkloadLogs_FollowSetsFollowFlag(t *testing.T) {
	// Arrange
	var got *workloadobsv1.GetWorkloadLogsRequest
	client := newTestClient(t, &mockServer{getLogs: func(req *workloadobsv1.GetWorkloadLogsRequest, _ workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
		got = req
		return nil
	}})

	// Act
	for _, err := range client.GetWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{Follow: true}) {
		if err != nil {
			t.Fatalf("GetWorkloadLogs: %v", err)
		}
	}

	// Assert
	if !got.Follow {
		t.Errorf("Follow = false, want true")
	}
}

func TestGetWorkloadLogs_YieldsErrorOnStreamFailure(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{getLogs: func(*workloadobsv1.GetWorkloadLogsRequest, workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
		return status.Error(codes.PermissionDenied, "no")
	}})

	// Act
	var gotErr error
	for _, err := range client.GetWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{}) {
		gotErr = err
	}

	// Assert
	if status.Code(gotErr) != codes.PermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", gotErr)
	}
}

func TestGetWorkloadLogs_StopsWhenCallerBreaks(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{getLogs: func(_ *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
		for range 1000 {
			if err := stream.Send(&workloadobsv1.LogEntry{Message: "x"}); err != nil {
				return err
			}
		}
		return nil
	}})

	// Act
	n := 0
	for _, err := range client.GetWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{Follow: true}) {
		if err != nil {
			t.Fatalf("GetWorkloadLogs: %v", err)
		}
		n++
		if n == 3 {
			break
		}
	}

	// Assert
	if n != 3 {
		t.Fatalf("n = %d, want 3", n)
	}
}

func TestGetWorkloadMetrics_SendsRequestAndReturnsPoints(t *testing.T) {
	// Arrange
	var got *workloadobsv1.GetWorkloadMetricsRequest
	client := newTestClient(t, &mockServer{getMetrics: func(_ context.Context, req *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error) {
		got = req
		return &workloadobsv1.GetWorkloadMetricsResponse{Points: []*workloadobsv1.MetricPoint{
			{Time: timestamppb.New(time.Unix(100, 0)), Value: 1.5},
		}}, nil
	}})
	start := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)

	// Act
	points, err := client.GetWorkloadMetrics(context.Background(), testWorkload, workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE, start, end, 30*time.Second)

	// Assert
	if err != nil {
		t.Fatalf("GetWorkloadMetrics: %v", err)
	}
	if len(points) != 1 || points[0].Value != 1.5 {
		t.Fatalf("points = %v", points)
	}
	if got.ProjectId != "proj-1" || got.EnvironmentId != "env-1" || got.WorkloadId != "app-1" ||
		got.Metric != workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_CPU_USAGE || got.StepSeconds != 30 {
		t.Errorf("request = %v", got)
	}
	if !got.StartTime.AsTime().Equal(start) || !got.EndTime.AsTime().Equal(end) {
		t.Errorf("range = %v..%v", got.StartTime.AsTime(), got.EndTime.AsTime())
	}
}

func TestGetWorkloadMetrics_ZeroStepLetsServerChoose(t *testing.T) {
	// Arrange
	var got *workloadobsv1.GetWorkloadMetricsRequest
	client := newTestClient(t, &mockServer{getMetrics: func(_ context.Context, req *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error) {
		got = req
		return &workloadobsv1.GetWorkloadMetricsResponse{}, nil
	}})

	// Act
	_, err := client.GetWorkloadMetrics(context.Background(), testWorkload, workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE, time.Unix(0, 0), time.Unix(60, 0), 0)

	// Assert
	if err != nil {
		t.Fatalf("GetWorkloadMetrics: %v", err)
	}
	if got.StepSeconds != 0 {
		t.Errorf("StepSeconds = %d, want 0", got.StepSeconds)
	}
}

func TestGetWorkloadMetrics_ReturnsErrorOnFailure(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{getMetrics: func(context.Context, *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error) {
		return nil, status.Error(codes.NotFound, "env")
	}})

	// Act
	_, err := client.GetWorkloadMetrics(context.Background(), testWorkload, workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_REQUEST_RATE, time.Unix(0, 0), time.Unix(60, 0), 0)

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Fatalf("err = %v, want NotFound", err)
	}
}

func TestGetWorkloadLogs_ReadsTheLastSecondsAgainWhenTheServerCutsAFollow(t *testing.T) {
	// Arrange
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entry := func(seconds int, message string) *workloadobsv1.LogEntry {
		return &workloadobsv1.LogEntry{Time: timestamppb.New(first.Add(time.Duration(seconds) * time.Second)), Pod: "p", Container: "c", Message: message}
	}
	var starts []time.Time
	var limits []int32
	client := newTestClient(t, &mockServer{getLogs: func(req *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
		limits = append(limits, req.Limit)
		if req.StartTime != nil {
			starts = append(starts, req.StartTime.AsTime())
		}
		lines := []*workloadobsv1.LogEntry{entry(100, "a"), entry(120, "x"), entry(140, "b")}
		if len(limits) > 1 {
			// "late" was written before "b" and ingested after it.
			lines = []*workloadobsv1.LogEntry{entry(120, "x"), entry(130, "late"), entry(140, "b"), entry(140, "same time, new"), entry(141, "c")}
		}
		for _, e := range lines {
			if err := stream.Send(e); err != nil {
				return err
			}
		}
		if len(limits) == 1 {
			return status.Error(codes.DeadlineExceeded, "follow again")
		}
		return nil
	}})

	// Act
	var got []string
	for e, err := range client.GetWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{Follow: true, Limit: 10}) {
		if err != nil {
			t.Fatalf("GetWorkloadLogs: %v", err)
		}
		got = append(got, e.Message)
	}

	// Assert
	if want := []string{"a", "x", "b", "late", "same time, new", "c"}; !slices.Equal(got, want) {
		t.Errorf("messages = %v, want %v", got, want)
	}
	if len(starts) != 1 || !starts[0].Equal(first.Add(110*time.Second)) {
		t.Errorf("starts = %v, want 30s before the newest line", starts)
	}
	// The lines written between the two streams are not cut to the first read's limit.
	if want := []int32{10, math.MaxInt32}; !slices.Equal(limits, want) {
		t.Errorf("limits = %v, want %v", limits, want)
	}
}

// A first read cut at its limit must not get older lines from the next one.
func TestGetWorkloadLogs_DoesNotReadBehindTheFirstLineReceived(t *testing.T) {
	// Arrange
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var starts []time.Time
	streams := 0
	client := newTestClient(t, &mockServer{getLogs: func(req *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
		streams++
		if req.StartTime != nil {
			starts = append(starts, req.StartTime.AsTime())
		}
		if err := stream.Send(&workloadobsv1.LogEntry{Time: timestamppb.New(at), Message: "a"}); err != nil {
			return err
		}
		if streams == 1 {
			return status.Error(codes.DeadlineExceeded, "follow again")
		}
		return nil
	}})

	// Act
	var got []string
	for e, err := range client.GetWorkloadLogs(context.Background(), testWorkload, workloadobs.LogsOptions{Follow: true, Limit: 1}) {
		if err != nil {
			t.Fatalf("GetWorkloadLogs: %v", err)
		}
		got = append(got, e.Message)
	}

	// Assert
	if !slices.Equal(got, []string{"a"}) || len(starts) != 1 || !starts[0].Equal(at) {
		t.Errorf("messages = %v, starts = %v", got, starts)
	}
}
