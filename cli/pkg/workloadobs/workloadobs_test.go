package workloadobs_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

type fakeServer struct {
	workloadobsv1.UnimplementedWorkloadObservabilityServiceServer

	gotLogsReq    *workloadobsv1.GetWorkloadLogsRequest
	gotQueryReq   *workloadobsv1.QueryWorkloadLogsRequest
	gotMetricsReq *workloadobsv1.GetWorkloadMetricsRequest
}

func fakeLogEntries() []*workloadobsv1.LogEntry {
	return []*workloadobsv1.LogEntry{
		{Time: timestamppb.New(time.Date(2026, 10, 6, 1, 2, 3, 0, time.UTC)), Pod: "web-abc", Container: "app", Message: "hello"},
		{Time: timestamppb.New(time.Date(2026, 10, 6, 1, 2, 4, 0, time.UTC)), Pod: "web-abc", Container: "app", Message: "world"},
	}
}

func (f *fakeServer) GetWorkloadLogs(req *workloadobsv1.GetWorkloadLogsRequest, stream workloadobsv1.WorkloadObservabilityService_GetWorkloadLogsServer) error {
	f.gotLogsReq = req
	for _, e := range fakeLogEntries() {
		if err := stream.Send(e); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeServer) QueryWorkloadLogs(_ context.Context, req *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
	f.gotQueryReq = req
	return &workloadobsv1.QueryWorkloadLogsResponse{Entries: fakeLogEntries()}, nil
}

func (f *fakeServer) GetWorkloadMetrics(_ context.Context, req *workloadobsv1.GetWorkloadMetricsRequest) (*workloadobsv1.GetWorkloadMetricsResponse, error) {
	f.gotMetricsReq = req
	return &workloadobsv1.GetWorkloadMetricsResponse{Points: []*workloadobsv1.MetricPoint{
		{Time: timestamppb.New(time.Date(2026, 10, 6, 1, 0, 0, 0, time.UTC)), Value: 0.25},
	}}, nil
}

var scope = []string{"--project", "proj-1", "--environment", "env-1", "--application", "app-1"}

func args(cmd ...string) []string { return append(append([]string{"workloads"}, cmd...), scope...) }

func TestWorkloadsLogs_PrintsLinesAndSendsApplicationScope(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, args("logs", "--pod", "web-abc", "--container", "app", "--contains", "hel", "--min-level", "warn", "--limit", "10")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	want := "2026-10-06T01:02:03Z web-abc/app hello\n2026-10-06T01:02:04Z web-abc/app world\n"
	if stdout.String() != want {
		t.Errorf("output = %q, want %q", stdout.String(), want)
	}
	if fake.gotLogsReq != nil {
		t.Errorf("without --follow the stream RPC was used: %v", fake.gotLogsReq)
	}
	r := fake.gotQueryReq
	if r == nil {
		t.Fatal("QueryWorkloadLogs was not called")
	}
	if r.ProjectId != "proj-1" || r.EnvironmentId != "env-1" || r.WorkloadId != "app-1" ||
		r.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION {
		t.Errorf("scope = %v", r)
	}
	if r.Pod != "web-abc" || r.Container != "app" || r.Contains != "hel" || r.MinLevel != workloadobsv1.LogLevel_LOG_LEVEL_WARN || r.Limit != 10 || r.StartTime != nil {
		t.Errorf("filters = %v", r)
	}
}

func TestWorkloadsLogs_FollowUsesTheStreamNotTheUnaryQuery(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, args("logs", "--follow")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.gotLogsReq == nil || !fake.gotLogsReq.Follow || fake.gotQueryReq != nil {
		t.Errorf("stream req = %v, unary req = %v; want stream with Follow and no unary call", fake.gotLogsReq, fake.gotQueryReq)
	}
}

func TestWorkloadsLogs_SinceWithoutFollowSetsStartOnTheUnaryQuery(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)
	before := time.Now()

	// Act
	err := execWorkloadCommand(t, f, stdout, args("logs", "--since", "30m")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if d := before.Add(-30 * time.Minute).Sub(fake.gotQueryReq.StartTime.AsTime()).Abs(); d > time.Minute {
		t.Errorf("start = %v, want about 30m before now", fake.gotQueryReq.StartTime.AsTime())
	}
}

func TestWorkloadsLogs_SinceSetsStartRelativeToNow(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)
	before := time.Now()

	// Act
	err := execWorkloadCommand(t, f, stdout, args("logs", "--since", "30m", "--follow")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !fake.gotLogsReq.Follow {
		t.Errorf("Follow = false, want true")
	}
	got := fake.gotLogsReq.StartTime.AsTime()
	if d := before.Add(-30 * time.Minute).Sub(got).Abs(); d > time.Minute {
		t.Errorf("start = %v, want about 30m before now", got)
	}
}

func TestWorkloadsLogs_JSONOutputIncludesAllFields(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{})

	// Act
	err := execWorkloadCommand(t, f, stdout, append(args("logs"), "-o", "json")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{`"message": "hello"`, `"pod": "web-abc"`, `"container": "app"`} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %s:\n%s", want, stdout.String())
		}
	}
}

func TestWorkloadsLogs_RequiresScopeFlags(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{})

	// Act
	err := execWorkloadCommand(t, f, stdout, "workloads", "logs", "--project", "proj-1")

	// Assert
	if err == nil {
		t.Fatal("err = nil, want required flag error")
	}
}

func TestWorkloadsMetrics_PrintsPointsAndSendsMetricAndStep(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, args("metrics", "--metric", "latency-p95", "--since", "2h", "--step", "1m")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "2026-10-06T01:00:00Z") || !strings.Contains(out, "0.25") {
		t.Errorf("output missing point:\n%s", out)
	}
	r := fake.gotMetricsReq
	if r.Metric != workloadobsv1.WorkloadMetric_WORKLOAD_METRIC_LATENCY_P95 || r.StepSeconds != 60 ||
		r.ProjectId != "proj-1" || r.WorkloadId != "app-1" ||
		r.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION {
		t.Errorf("request = %v", r)
	}
	if span := r.EndTime.AsTime().Sub(r.StartTime.AsTime()); span != 2*time.Hour {
		t.Errorf("span = %v, want 2h", span)
	}
}

func TestWorkloadsMetrics_DefaultsToLastHour(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, args("metrics", "--metric", "cpu")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if span := fake.gotMetricsReq.EndTime.AsTime().Sub(fake.gotMetricsReq.StartTime.AsTime()); span != time.Hour {
		t.Errorf("span = %v, want 1h", span)
	}
}

func TestWorkloadsMetrics_RejectsUnknownMetric(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{})

	// Act
	err := execWorkloadCommand(t, f, stdout, args("metrics", "--metric", "bogus")...)

	// Assert
	if err == nil || !strings.Contains(err.Error(), "request-rate") {
		t.Fatalf("err = %v, want message listing valid metrics", err)
	}
}

func TestWorkloadsMetrics_RequiresMetricFlag(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeServer{})

	// Act
	err := execWorkloadCommand(t, f, stdout, args("metrics")...)

	// Assert
	if err == nil {
		t.Fatal("err = nil, want required flag error")
	}
}

func TestWorkloadsLogs_FunctionFlagSendsFunctionKind(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, "workloads", "logs", "--project", "proj-1", "--environment", "env-1", "--function", "fn-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	r := fake.gotQueryReq
	if r.WorkloadId != "fn-1" || r.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION {
		t.Errorf("scope = %v", r)
	}
}

func TestWorkloadsMetrics_FunctionFlagSendsFunctionKind(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, "workloads", "metrics", "--project", "proj-1", "--environment", "env-1", "--function", "fn-1", "--metric", "request-rate")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	r := fake.gotMetricsReq
	if r.WorkloadId != "fn-1" || r.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_FUNCTION {
		t.Errorf("scope = %v", r)
	}
}

func TestWorkloadsLogs_JobFlagSendsJobKind(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, "workloads", "logs", "--project", "proj-1", "--environment", "env-1", "--job", "job-1")

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	r := fake.gotQueryReq
	if r.WorkloadId != "job-1" || r.WorkloadKind != workloadobsv1.WorkloadKind_WORKLOAD_KIND_JOB {
		t.Errorf("scope = %v", r)
	}
}

// A Job has no metric series, so metrics does not offer --job.
func TestWorkloadsMetrics_HasNoJobFlag(t *testing.T) {
	// Arrange
	fake := &fakeServer{}
	f, stdout := newTestFactory(t, fake)

	// Act
	err := execWorkloadCommand(t, f, stdout, "workloads", "metrics", "--project", "proj-1", "--environment", "env-1", "--job", "job-1", "--metric", "cpu")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "unknown flag: --job") {
		t.Fatalf("err = %v, want unknown flag", err)
	}
}

func TestWorkloads_RequireExactlyOneOfApplicationAndFunction(t *testing.T) {
	cases := map[string][]string{
		"neither": {"--project", "proj-1", "--environment", "env-1"},
		"both":    {"--project", "proj-1", "--environment", "env-1", "--application", "app-1", "--function", "fn-1"},
	}
	for name, flags := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeServer{}
			f, stdout := newTestFactory(t, fake)

			// Act
			err := execWorkloadCommand(t, f, stdout, append([]string{"workloads", "logs"}, flags...)...)

			// Assert
			if err == nil {
				t.Fatal("exec succeeded, want an error")
			}
			if fake.gotLogsReq != nil || fake.gotQueryReq != nil {
				t.Errorf("server was called: stream=%v unary=%v", fake.gotLogsReq, fake.gotQueryReq)
			}
		})
	}
}
