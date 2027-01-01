package application_test

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

type mockJobServer struct {
	applicationv1.UnimplementedJobServiceServer
	createJob   func(context.Context, *applicationv1.CreateJobRequest) (*applicationv1.Job, error)
	getJob      func(context.Context, *applicationv1.GetJobRequest) (*applicationv1.Job, error)
	listJobs    func(context.Context, *applicationv1.ListJobsRequest) (*applicationv1.ListJobsResponse, error)
	updateJob   func(context.Context, *applicationv1.UpdateJobRequest) (*applicationv1.Job, error)
	deleteJob   func(context.Context, *applicationv1.DeleteJobRequest) (*applicationv1.DeleteJobResponse, error)
	runJob      func(context.Context, *applicationv1.RunJobRequest) (*applicationv1.RunJobResponse, error)
	listJobRuns func(context.Context, *applicationv1.ListJobRunsRequest) (*applicationv1.ListJobRunsResponse, error)
}

func (m *mockJobServer) CreateJob(ctx context.Context, r *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
	return m.createJob(ctx, r)
}
func (m *mockJobServer) GetJob(ctx context.Context, r *applicationv1.GetJobRequest) (*applicationv1.Job, error) {
	return m.getJob(ctx, r)
}
func (m *mockJobServer) ListJobs(ctx context.Context, r *applicationv1.ListJobsRequest) (*applicationv1.ListJobsResponse, error) {
	return m.listJobs(ctx, r)
}
func (m *mockJobServer) UpdateJob(ctx context.Context, r *applicationv1.UpdateJobRequest) (*applicationv1.Job, error) {
	return m.updateJob(ctx, r)
}
func (m *mockJobServer) DeleteJob(ctx context.Context, r *applicationv1.DeleteJobRequest) (*applicationv1.DeleteJobResponse, error) {
	return m.deleteJob(ctx, r)
}
func (m *mockJobServer) RunJob(ctx context.Context, r *applicationv1.RunJobRequest) (*applicationv1.RunJobResponse, error) {
	return m.runJob(ctx, r)
}
func (m *mockJobServer) ListJobRuns(ctx context.Context, r *applicationv1.ListJobRunsRequest) (*applicationv1.ListJobRunsResponse, error) {
	return m.listJobRuns(ctx, r)
}

func newJobTestClient(t *testing.T, srv applicationv1.JobServiceServer, opts ...application.Option) *application.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	applicationv1.RegisterJobServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return application.NewClient(conn, opts...)
}

func TestCreateJob_SendsRequestAndRetriesUnavailable(t *testing.T) {
	// Arrange: the Namespace is not ready on the first attempt
	calls := 0
	var got *applicationv1.CreateJobRequest
	client := newJobTestClient(t, &mockJobServer{createJob: func(_ context.Context, r *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
		calls++
		got = r
		if calls == 1 {
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		}
		return &applicationv1.Job{JobId: "job-1"}, nil
	}}, application.WithCreateRetry(3, time.Millisecond))

	// Act
	job, err := client.CreateJob(context.Background(), &applicationv1.CreateJobRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", Settings: &applicationv1.JobSettings{DisplayName: "migrate"},
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateJob: %v", err)
	}
	if job.JobId != "job-1" || calls != 2 || got.Settings.DisplayName != "migrate" || got.ProjectId != "p-1" {
		t.Errorf("job = %+v, calls = %d, req = %+v", job, calls, got)
	}
}

func TestCreateJob_DoesNotRetryOtherErrors(t *testing.T) {
	calls := 0
	client := newJobTestClient(t, &mockJobServer{createJob: func(context.Context, *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
		calls++
		return nil, status.Error(codes.InvalidArgument, "bad")
	}}, application.WithCreateRetry(3, time.Millisecond))

	_, err := client.CreateJob(context.Background(), &applicationv1.CreateJobRequest{})

	if status.Code(err) != codes.InvalidArgument || calls != 1 {
		t.Errorf("err = %v, calls = %d, want InvalidArgument after one call", err, calls)
	}
}

func TestGetUpdateDeleteRunJob_SendTheirIdentifiers(t *testing.T) {
	// Arrange
	var scope [4]string
	record := func(i int, p, e, id string) { scope[0], scope[1], scope[2], scope[3] = p, e, id, string(rune('0'+i)) }
	client := newJobTestClient(t, &mockJobServer{
		getJob: func(_ context.Context, r *applicationv1.GetJobRequest) (*applicationv1.Job, error) {
			record(1, r.ProjectId, r.EnvironmentId, r.JobId)
			return &applicationv1.Job{JobId: r.JobId}, nil
		},
		updateJob: func(_ context.Context, r *applicationv1.UpdateJobRequest) (*applicationv1.Job, error) {
			record(2, r.ProjectId, r.EnvironmentId, r.JobId)
			return &applicationv1.Job{JobId: r.JobId}, nil
		},
		deleteJob: func(_ context.Context, r *applicationv1.DeleteJobRequest) (*applicationv1.DeleteJobResponse, error) {
			record(3, r.ProjectId, r.EnvironmentId, r.JobId)
			return &applicationv1.DeleteJobResponse{}, nil
		},
		runJob: func(_ context.Context, r *applicationv1.RunJobRequest) (*applicationv1.RunJobResponse, error) {
			record(4, r.ProjectId, r.EnvironmentId, r.JobId)
			return &applicationv1.RunJobResponse{RunName: r.JobId + "-x"}, nil
		},
	})
	ctx := context.Background()

	// Act & Assert
	if _, err := client.GetJob(ctx, "p", "e", "job-1"); err != nil || scope != [4]string{"p", "e", "job-1", "1"} {
		t.Errorf("GetJob: %v %v", err, scope)
	}
	if _, err := client.UpdateJob(ctx, &applicationv1.UpdateJobRequest{ProjectId: "p", EnvironmentId: "e", JobId: "job-2"}); err != nil || scope != [4]string{"p", "e", "job-2", "2"} {
		t.Errorf("UpdateJob: %v %v", err, scope)
	}
	if err := client.DeleteJob(ctx, "p", "e", "job-3"); err != nil || scope != [4]string{"p", "e", "job-3", "3"} {
		t.Errorf("DeleteJob: %v %v", err, scope)
	}
	name, err := client.RunJob(ctx, "p", "e", "job-4")
	if err != nil || name != "job-4-x" || scope != [4]string{"p", "e", "job-4", "4"} {
		t.Errorf("RunJob: %q %v %v", name, err, scope)
	}
}

func TestListJobs_IteratesAllPages(t *testing.T) {
	// Arrange
	client := newJobTestClient(t, &mockJobServer{listJobs: func(_ context.Context, r *applicationv1.ListJobsRequest) (*applicationv1.ListJobsResponse, error) {
		if r.PageToken == "" {
			return &applicationv1.ListJobsResponse{Jobs: []*applicationv1.Job{{JobId: "job-1"}, {JobId: "job-2"}}, NextPageToken: "t1"}, nil
		}
		return &applicationv1.ListJobsResponse{Jobs: []*applicationv1.Job{{JobId: "job-3"}}}, nil
	}})

	// Act
	var ids []string
	for j, err := range client.ListJobs(context.Background(), "p", "e") {
		if err != nil {
			t.Fatalf("ListJobs: %v", err)
		}
		ids = append(ids, j.JobId)
	}

	// Assert
	if len(ids) != 3 || ids[2] != "job-3" {
		t.Errorf("ids = %v", ids)
	}
}

func TestListJobRuns_ReturnsTheRuns(t *testing.T) {
	client := newJobTestClient(t, &mockJobServer{listJobRuns: func(_ context.Context, r *applicationv1.ListJobRunsRequest) (*applicationv1.ListJobRunsResponse, error) {
		return &applicationv1.ListJobRunsResponse{Runs: []*applicationv1.JobRun{{RunName: r.JobId + "-a"}}}, nil
	}})

	runs, err := client.ListJobRuns(context.Background(), "p", "e", "job-1")

	if err != nil || len(runs) != 1 || runs[0].RunName != "job-1-a" {
		t.Errorf("runs = %v, err = %v", runs, err)
	}
}

func TestRunJob_SendsTheRequestIDOnlyWhenGiven(t *testing.T) {
	// Arrange
	var got []string
	client := newJobTestClient(t, &mockJobServer{runJob: func(_ context.Context, r *applicationv1.RunJobRequest) (*applicationv1.RunJobResponse, error) {
		got = append(got, r.GetRequestId())
		return &applicationv1.RunJobResponse{RunName: "job-1-x"}, nil
	}})

	// Act
	_, errPlain := client.RunJob(context.Background(), "p", "e", "job-1")
	_, errKeyed := client.RunJob(context.Background(), "p", "e", "job-1", application.WithRunRequestID("req-1"))

	// Assert
	if errPlain != nil || errKeyed != nil || !slices.Equal(got, []string{"", "req-1"}) {
		t.Errorf("request ids = %q, errors %v %v", got, errPlain, errKeyed)
	}
}

func TestWaitJob_PollsUntilTheJobSettles(t *testing.T) {
	// Arrange
	phases := []commonv1.ResourcePhase{commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}
	calls := 0
	client := newJobTestClient(t, &mockJobServer{getJob: func(context.Context, *applicationv1.GetJobRequest) (*applicationv1.Job, error) {
		calls++
		return &applicationv1.Job{Status: &commonv1.ResourceStatus{Phase: phases[min(calls, len(phases))-1]}}, nil
	}})

	// Act
	got, err := client.WaitJob(context.Background(), "p", "e", "j", time.Millisecond)

	// Assert
	if err != nil {
		t.Fatalf("WaitJob: %v", err)
	}
	if calls != 2 || got.GetStatus().GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE {
		t.Fatalf("calls = %d, status = %v", calls, got.GetStatus())
	}
}
