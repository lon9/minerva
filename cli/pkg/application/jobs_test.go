package application_test

import (
	"cmp"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

type fakeJobServer struct {
	applicationv1.UnimplementedJobServiceServer
	job  *applicationv1.Job
	jobs []*applicationv1.Job
	runs []*applicationv1.JobRun

	created *applicationv1.CreateJobRequest
	updated *applicationv1.UpdateJobRequest
	deleted *applicationv1.DeleteJobRequest
	ran     *applicationv1.RunJobRequest
}

func (f *fakeJobServer) CreateJob(_ context.Context, r *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
	f.created = r
	return &applicationv1.Job{JobId: "job-1", Name: r.Name, Settings: r.Settings}, nil
}

func (f *fakeJobServer) GetJob(context.Context, *applicationv1.GetJobRequest) (*applicationv1.Job, error) {
	return f.job, nil
}

func (f *fakeJobServer) ListJobs(context.Context, *applicationv1.ListJobsRequest) (*applicationv1.ListJobsResponse, error) {
	return &applicationv1.ListJobsResponse{Jobs: f.jobs}, nil
}

func (f *fakeJobServer) UpdateJob(_ context.Context, r *applicationv1.UpdateJobRequest) (*applicationv1.Job, error) {
	f.updated = r
	return &applicationv1.Job{JobId: r.JobId, Name: "migrate", Settings: r.Resource.GetSettings()}, nil
}

func (f *fakeJobServer) DeleteJob(_ context.Context, r *applicationv1.DeleteJobRequest) (*applicationv1.DeleteJobResponse, error) {
	f.deleted = r
	return &applicationv1.DeleteJobResponse{}, nil
}

func (f *fakeJobServer) RunJob(_ context.Context, r *applicationv1.RunJobRequest) (*applicationv1.RunJobResponse, error) {
	f.ran = r
	return &applicationv1.RunJobResponse{RunName: r.JobId + "-abcde12345"}, nil
}

func (f *fakeJobServer) ListJobRuns(context.Context, *applicationv1.ListJobRunsRequest) (*applicationv1.ListJobRunsResponse, error) {
	return &applicationv1.ListJobRunsResponse{Runs: f.runs}, nil
}

func scopeArgs() []string { return []string{"--project", "p-1", "--environment", "env-1"} }

func TestJobsCreate_SendsEverySetting(t *testing.T) {
	// Arrange
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)
	args := append([]string{"jobs", "create"}, scopeArgs()...)
	args = append(args, "--name", "migrate", "--display-name", "Migrate", "--build", "bld-1", "--command", "migrate", "--arg", "--all",
		"--env", "A=1", "--env", "B=x=y", "--config", "web-1", "--schedule", "0 3 * * *", "--concurrency", "allow",
		"--starting-deadline", "30", "--active-deadline", "600", "--backoff-limit", "2", "--cpu-request", "250m")

	// Act
	err := execApplicationCommand(t, f, stdout, args...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.created
	if got == nil || got.ProjectId != "p-1" || got.EnvironmentId != "env-1" {
		t.Fatalf("CreateJob got %+v", got)
	}
	s := got.Settings
	if got.Name != "migrate" {
		t.Errorf("name = %q, want it sent as the unique name", got.Name)
	}
	if s.DisplayName != "Migrate" || s.BuildId != "bld-1" || s.ConfigRef != "web-1" || s.Schedule != "0 3 * * *" {
		t.Errorf("settings = %+v", s)
	}
	if len(s.Container.Command) != 1 || s.Container.Command[0] != "migrate" || len(s.Container.Args) != 1 || s.Container.Args[0] != "--all" {
		t.Errorf("container = %+v", s.Container)
	}
	if len(s.Container.Env) != 2 || s.Container.Env[1].Name != "B" || s.Container.Env[1].Value != "x=y" {
		t.Errorf("env = %+v", s.Container.Env)
	}
	if s.ConcurrencyPolicy != applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_ALLOW ||
		s.StartingDeadlineSeconds != 30 || s.ActiveDeadlineSeconds != 600 || s.BackoffLimit != 2 {
		t.Errorf("limits = %+v", s)
	}
	if s.Resources.GetRequests().GetCpu() != "250m" {
		t.Errorf("resources = %+v", s.Resources)
	}
	if !strings.Contains(stdout.String(), "job-1") {
		t.Errorf("output = %q, want the new job's id", stdout.String())
	}
}

func TestJobsCreate_RequiresNameAndBuild(t *testing.T) {
	cases := map[string][]string{
		"no name":  {"--build", "bld-1"},
		"no build": {"--name", "x"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, &fakeJobServer{})

			err := execApplicationCommand(t, f, stdout, append(append([]string{"jobs", "create"}, scopeArgs()...), extra...)...)

			if err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestJobsCreate_RejectsAnUnknownConcurrencyWithoutCallingTheServer(t *testing.T) {
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	err := execApplicationCommand(t, f, stdout, append(append([]string{"jobs", "create"}, scopeArgs()...),
		"--name", "x", "--build", "bld-1", "--concurrency", "replace")...)

	if err == nil || fake.created != nil {
		t.Errorf("err = %v, created = %+v, want a client-side error", err, fake.created)
	}
}

func TestJobsCreate_RejectsAMalformedEnv(t *testing.T) {
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	err := execApplicationCommand(t, f, stdout, append(append([]string{"jobs", "create"}, scopeArgs()...),
		"--name", "x", "--build", "bld-1", "--env", "NOEQUALS")...)

	if err == nil || fake.created != nil {
		t.Errorf("err = %v, created = %+v", err, fake.created)
	}
}

func TestJobsUpdate_SendsOnlyTheGivenFlagsAsAnUpdateMask(t *testing.T) {
	// Arrange
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, append(append([]string{"jobs", "update", jobID}, scopeArgs()...),
		"--build", "bld-2", "--display-name", "Renamed", "--command", "run", "--backoff-limit", "3")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, stdout.String())
	}
	got := fake.updated
	s := got.Resource.GetSettings()
	if got.JobId != jobID || s.BuildId != "bld-2" || s.DisplayName != "Renamed" || s.BackoffLimit != 3 || s.Container.Command[0] != "run" {
		t.Errorf("UpdateJob got %+v", got)
	}
	want := "settings.display_name,settings.build_id,settings.container.command,settings.backoff_limit"
	if paths := strings.Join(got.UpdateMask.GetPaths(), ","); paths != want {
		t.Errorf("mask = %q, want %q", paths, want)
	}
}

func TestJobsUpdate_ClearsTheScheduleWithAnEmptyFlag(t *testing.T) {
	// Arrange
	fake := &fakeJobServer{job: &applicationv1.Job{JobId: jobID, Etag: "e1"}}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	// Act
	err := execApplicationCommand(t, f, stdout, append(append([]string{"jobs", "update", jobID}, scopeArgs()...), "--schedule", "")...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.updated.Resource.GetEtag() != "e1" {
		t.Errorf("etag = %q, want the one read", fake.updated.Resource.GetEtag())
	}
	if fake.updated.Resource.GetSettings().GetSchedule() != "" || strings.Join(fake.updated.UpdateMask.GetPaths(), ",") != "settings.schedule" {
		t.Errorf("got %+v, want settings.schedule named with no value", fake.updated)
	}
}

func TestJobsUpdate_NeedsAtLeastOneFlag(t *testing.T) {
	fake := &fakeJobServer{job: &applicationv1.Job{JobId: "job-1", Settings: &applicationv1.JobSettings{}}}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	err := execApplicationCommand(t, f, stdout, append([]string{"jobs", "update", jobID}, scopeArgs()...)...)

	if err == nil || fake.updated != nil {
		t.Errorf("err = %v, updated = %+v, want a client-side error", err, fake.updated)
	}
}

func TestJobsGetAndList_PrintTheScheduleAndLastRun(t *testing.T) {
	// Arrange
	job := &applicationv1.Job{JobId: "job-1", Settings: &applicationv1.JobSettings{DisplayName: "migrate", BuildId: "bld-1", Schedule: "0 3 * * *"},
		LastScheduleTime: timestamppb.New(time.Date(2026, 10, 5, 3, 0, 0, 0, time.UTC))}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, &fakeJobServer{job: job, jobs: []*applicationv1.Job{job}})

	for _, verb := range [][]string{{"jobs", "get", jobID}, {"jobs", "list"}} {
		stdout.Reset()

		// Act
		err := execApplicationCommand(t, f, stdout, append(verb, scopeArgs()...)...)

		// Assert
		if err != nil {
			t.Fatalf("%v: %v", verb, err)
		}
		for _, want := range []string{"job-1", "migrate", "0 3 * * *", "2026-10-05T03:00:00Z"} {
			if !strings.Contains(stdout.String(), want) {
				t.Errorf("%v output = %q, want %q", verb, stdout.String(), want)
			}
		}
	}
}

func TestJobsRun_PrintsTheRunName(t *testing.T) {
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	err := execApplicationCommand(t, f, stdout, append([]string{"jobs", "run", jobID}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.ran == nil || fake.ran.JobId != jobID || !strings.Contains(stdout.String(), jobID+"-abcde12345") {
		t.Errorf("ran = %+v, output = %q", fake.ran, stdout.String())
	}
}

func TestJobsRuns_PrintsEachRun(t *testing.T) {
	// Arrange
	start := timestamppb.New(time.Date(2026, 10, 5, 3, 0, 0, 0, time.UTC))
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, &fakeJobServer{runs: []*applicationv1.JobRun{
		{RunName: "job-1-a", Trigger: applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_MANUAL, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Running"}, StartTime: start},
		{RunName: "job-1-b", Trigger: applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_SCHEDULE, Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, Reason: "BackoffLimitExceeded"}, FailedPods: 3},
	}})

	// Act
	err := execApplicationCommand(t, f, stdout, append([]string{"jobs", "runs", jobID}, scopeArgs()...)...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	for _, want := range []string{"job-1-a", "manual", "In progress", "job-1-b", "schedule", "Failed", "BackoffLimitExceeded"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output = %q, want %q", stdout.String(), want)
		}
	}
}

func TestJobsDelete_WithYesDeletes(t *testing.T) {
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	err := execApplicationCommand(t, f, stdout, append([]string{"jobs", "delete", jobID, "--yes"}, scopeArgs()...)...)

	if err != nil || fake.deleted == nil || fake.deleted.JobId != jobID || fake.deleted.ProjectId != "p-1" {
		t.Errorf("err = %v, deleted = %+v", err, fake.deleted)
	}
}

func TestJobsByName_ResolvesTheNameToTheJobID(t *testing.T) {
	// Arrange
	job := &applicationv1.Job{JobId: "job-7", Name: "migrate", Settings: &applicationv1.JobSettings{DisplayName: "Migrate", BuildId: "bld-1"}}
	fake := &fakeJobServer{job: job, jobs: []*applicationv1.Job{job}}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	// Act
	updateErr := execApplicationCommand(t, f, stdout, append([]string{"jobs", "update", "migrate", "--display-name", "M2"}, scopeArgs()...)...)
	deleteErr := execApplicationCommand(t, f, stdout, append([]string{"jobs", "delete", "migrate", "--yes"}, scopeArgs()...)...)
	unknownErr := execApplicationCommand(t, f, stdout, append([]string{"jobs", "get", "nope"}, scopeArgs()...)...)

	// Assert
	if updateErr != nil || fake.updated.GetJobId() != "job-7" {
		t.Errorf("update: err=%v got %+v", updateErr, fake.updated)
	}
	if deleteErr != nil || fake.deleted.GetJobId() != "job-7" {
		t.Errorf("delete: err=%v got %+v", deleteErr, fake.deleted)
	}
	if unknownErr == nil {
		t.Error("get of an unknown name: expected an error")
	}
}

func TestJobsRunAndRunsByName_ResolveTheNameToTheJobID(t *testing.T) {
	// Arrange
	job := &applicationv1.Job{JobId: "job-7", Name: "migrate", Settings: &applicationv1.JobSettings{DisplayName: "Migrate", BuildId: "bld-1"}}
	fake := &fakeJobServer{jobs: []*applicationv1.Job{job}}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	// Act
	runErr := execApplicationCommand(t, f, stdout, append([]string{"jobs", "run", "migrate"}, scopeArgs()...)...)
	runsErr := execApplicationCommand(t, f, stdout, append([]string{"jobs", "runs", "migrate"}, scopeArgs()...)...)

	// Assert
	if runErr != nil || fake.ran.GetJobId() != "job-7" {
		t.Errorf("run: err=%v got %+v", runErr, fake.ran)
	}
	if runsErr != nil {
		t.Errorf("runs: %v", runsErr)
	}
}

func TestJobsRun_SendsTheRequestID(t *testing.T) {
	fake := &fakeJobServer{}
	f, stdout := newTestFactoryWithJobs(t, &fakeApplicationServer{}, fake)

	err := execApplicationCommand(t, f, stdout, append([]string{"jobs", "run", jobID, "--request-id", "req-7"}, scopeArgs()...)...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.ran.GetRequestId() != "req-7" {
		t.Errorf("request_id = %q, want req-7", fake.ran.GetRequestId())
	}
}

func TestJobsCreate_WaitReportsTheSettledJob(t *testing.T) {
	// Arrange
	jobs := &waitingJobServer{phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}
	f, stdout := newTestFactoryWithJobs(t, applicationv1.UnimplementedApplicationServiceServer{}, jobs)

	// Act
	err := execApplicationCommand(t, f, stdout, "jobs", "create", "--project", "p", "--environment", "e", "--name", "n", "--build", "b", "--wait")

	// Assert
	require.NoError(t, err)
	require.Contains(t, stdout.String(), "is ready")
}

func TestJobsCreate_WaitFailsWhenTheJobFails(t *testing.T) {
	// Arrange
	jobs := &waitingJobServer{phase: commonv1.ResourcePhase_RESOURCE_PHASE_FAILED}
	f, stdout := newTestFactoryWithJobs(t, applicationv1.UnimplementedApplicationServiceServer{}, jobs)

	// Act
	err := execApplicationCommand(t, f, stdout, "jobs", "create", "--project", "p", "--environment", "e", "--name", "n", "--build", "b", "--wait")

	// Assert
	require.ErrorContains(t, err, "did not become ready")
}

func TestJobsCreate_WaitStopsOnAReasonOnlyTheUserCanFix(t *testing.T) {
	// Arrange
	jobs := &waitingJobServer{phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, reason: "ConfigNotFound"}
	f, stdout := newTestFactoryWithJobs(t, applicationv1.UnimplementedApplicationServiceServer{}, jobs)

	// Act
	err := execApplicationCommand(t, f, stdout, "jobs", "create", "--project", "p", "--environment", "e", "--name", "n", "--build", "b", "--wait", "--wait-timeout", "5s")

	// Assert
	require.ErrorContains(t, err, "did not become ready")
}

type waitingJobServer struct {
	applicationv1.UnimplementedJobServiceServer
	phase  commonv1.ResourcePhase
	reason string
}

func (s *waitingJobServer) CreateJob(context.Context, *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
	return &applicationv1.Job{JobId: jobID, Name: "n"}, nil
}

func (s *waitingJobServer) GetJob(context.Context, *applicationv1.GetJobRequest) (*applicationv1.Job, error) {
	return &applicationv1.Job{JobId: jobID, Name: "n", Status: &commonv1.ResourceStatus{Phase: s.phase, Reason: cmp.Or(s.reason, "R")}}, nil
}

type waitingApplicationServer struct {
	applicationv1.UnimplementedApplicationServiceServer
}

func (waitingApplicationServer) CreateApplication(context.Context, *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
	return &applicationv1.Application{ApplicationId: appID, DisplayName: "web"}, nil
}

func (waitingApplicationServer) GetApplication(context.Context, *applicationv1.GetApplicationRequest) (*applicationv1.Application, error) {
	return &applicationv1.Application{ApplicationId: appID, Status: &commonv1.ResourceStatus{
		Phase: commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, Reason: "NoActiveRelease",
	}}, nil
}

func TestApplicationsCreate_WaitSucceedsOnceRegistered(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, waitingApplicationServer{})

	// Act
	err := execApplicationCommand(t, f, stdout, "applications", "create", "--project", "p", "--environment", "e", "--name", "web", "--wait")

	// Assert
	require.NoError(t, err)
	require.Contains(t, stdout.String(), "is ready")
}
