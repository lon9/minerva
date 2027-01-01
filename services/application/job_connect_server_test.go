package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/services/application"
)

// fakeJobOps records the calls the Connect handler forwards.
type fakeJobOps struct {
	job  *paasv1beta1.Job
	list []paasv1beta1.Job
	next string
	runs []application.JobRun
	name string
	err  error

	calls      int
	gotCreate  application.JobCreateInput
	gotUpdate  application.JobUpdateInput
	gotName    string
	gotProject string
	gotEnv     string
	gotJobID   string
	gotSize    int
	gotToken   string
}

func (f *fakeJobOps) CreateJob(_ context.Context, in application.JobCreateInput) (*paasv1beta1.Job, error) {
	f.calls++
	f.gotCreate = in
	return f.job, f.err
}

func (f *fakeJobOps) GetJob(_ context.Context, p, e, id string) (*paasv1beta1.Job, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotJobID = p, e, id
	return f.job, f.err
}

func (f *fakeJobOps) ListJobs(_ context.Context, p, e, name string, size int, token string) ([]paasv1beta1.Job, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotName, f.gotSize, f.gotToken = p, e, name, size, token
	return f.list, f.next, f.err
}

func (f *fakeJobOps) UpdateJob(_ context.Context, in application.JobUpdateInput) (*paasv1beta1.Job, error) {
	f.calls++
	f.gotUpdate = in
	return f.job, f.err
}

func (f *fakeJobOps) DeleteJob(_ context.Context, p, e, id string) error {
	f.calls++
	f.gotProject, f.gotEnv, f.gotJobID = p, e, id
	return f.err
}

func (f *fakeJobOps) RunJob(_ context.Context, p, e, id, _ string) (string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotJobID = p, e, id
	return f.name, f.err
}

func (f *fakeJobOps) ListJobRuns(_ context.Context, p, e, id string) ([]application.JobRun, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotJobID = p, e, id
	return f.runs, f.err
}

func sampleJob() *paasv1beta1.Job {
	last, ok := metav1.NewTime(time.Unix(8000, 0)), metav1.NewTime(time.Unix(7500, 0))
	j := existingJob(testJobID, func(s *paasv1beta1.JobSpec) {
		s.Container = paasv1beta1.JobContainerSpec{Command: []string{"migrate"}, Args: []string{"--all"}, Env: []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}}
		s.ConfigRef = "web-1"
		s.Resources = &paasv1beta1.ResourceSpec{Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("250m")}}
		s.Schedule = "0 3 * * *"
		s.ConcurrencyPolicy = paasv1beta1.JobConcurrencyAllow
		s.BackoffLimit = 2
	})
	j.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0))
	j.Status.LastScheduleTime, j.Status.LastSuccessTime = &last, &ok
	j.Status.Conditions = []metav1.Condition{{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Scheduled"}}
	return j
}

func newJobServer(ops *fakeJobOps, authz *authztest.FakePermissionChecker, opts ...application.ServerOption) *application.Server {
	return application.NewServer(&fakeApplicationOps{}, authz, append([]application.ServerOption{application.WithJobs(ops)}, opts...)...)
}

func TestServer_CreateJob_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	ops := &fakeJobOps{job: sampleJob()}
	authz := authztest.NewAllowAllPermissionChecker()
	s := newJobServer(ops, authz)

	// Act
	resp, err := s.CreateJob(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateJobRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "migrate-job",
		Settings: &applicationv1.JobSettings{
			DisplayName: "migrate", BuildId: testBuildID,
			Container:               &applicationv1.JobContainer{Command: []string{"migrate"}, Args: []string{"--all"}, Env: []*applicationv1.EnvVar{{Name: "A", Value: "1"}}},
			ConfigRef:               "web-1",
			Resources:               &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{Cpu: "250m"}},
			Schedule:                "0 3 * * *",
			ConcurrencyPolicy:       applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_ALLOW,
			StartingDeadlineSeconds: 30, ActiveDeadlineSeconds: 600, BackoffLimit: 2,
		},
	})))

	// Assert: request side
	require.NoError(t, err)
	require.Equal(t, "application.jobs.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	in := ops.gotCreate
	require.Equal(t, testProject, in.ProjectID)
	require.Equal(t, testEnvID, in.EnvironmentID)
	require.Equal(t, "migrate-job", in.Spec.Name)
	require.Equal(t, "migrate", in.Spec.DisplayName)
	require.Equal(t, testBuildID, in.Spec.BuildRef)
	require.Equal(t, paasv1beta1.JobContainerSpec{Command: []string{"migrate"}, Args: []string{"--all"}, Env: []paasv1beta1.EnvVar{{Name: "A", Value: "1"}}}, in.Spec.Container)
	require.Equal(t, "web-1", in.Spec.ConfigRef)
	require.Equal(t, "250m", in.Spec.Resources.Requests.Cpu().String())
	require.Equal(t, "0 3 * * *", in.Spec.Schedule)
	require.Equal(t, paasv1beta1.JobConcurrencyAllow, in.Spec.ConcurrencyPolicy)
	require.Equal(t, [3]int32{30, 600, 2}, [3]int32{in.Spec.StartingDeadlineSeconds, in.Spec.ActiveDeadlineSeconds, in.Spec.BackoffLimit})
	// Assert: response side
	got := resp
	require.Equal(t, testJobID, got.GetJobId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, "migrate", got.GetSettings().GetDisplayName())
	require.Equal(t, testBuildID, got.GetSettings().GetBuildId())
	require.Equal(t, []string{"migrate"}, got.GetSettings().GetContainer().GetCommand())
	require.Equal(t, "A", got.GetSettings().GetContainer().GetEnv()[0].GetName())
	require.Equal(t, "250m", got.GetSettings().GetResources().GetRequests().GetCpu())
	require.Equal(t, applicationv1.JobConcurrencyPolicy_JOB_CONCURRENCY_POLICY_ALLOW, got.GetSettings().GetConcurrencyPolicy())
	require.Equal(t, int64(8000), got.GetLastScheduleTime().GetSeconds())
	require.Equal(t, int64(7500), got.GetLastSuccessTime().GetSeconds())
	require.Equal(t, int64(7000), got.GetCreateTime().GetSeconds())
	require.Equal(t, "Scheduled", got.GetConditions()[0].GetReason())
}

func TestServer_CreateJob_RejectsAnUnparsableQuantity(t *testing.T) {
	ops := &fakeJobOps{job: sampleJob()}
	s := newJobServer(ops, authztest.NewAllowAllPermissionChecker())

	_, err := s.CreateJob(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateJobRequest{
		ProjectId: testProject, EnvironmentId: testEnvID,
		Settings: &applicationv1.JobSettings{Resources: &applicationv1.ResourceRequirements{Requests: &applicationv1.ResourceQuantities{Cpu: "lots"}}},
	})))

	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_JobRPCs_RequireTheMatchingPermissionOnTheProject(t *testing.T) {
	type call func(*application.Server) error
	ctx := context.Background()
	cases := map[string]struct {
		key  string
		call call
	}{
		"CreateJob": {"application.jobs.create", func(s *application.Server) error {
			_, err := s.CreateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.CreateJobRequest{ProjectId: testProject})))
			return err
		}},
		"UpdateJob": {"application.jobs.update", func(s *application.Server) error {
			_, err := s.UpdateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateJobRequest{ProjectId: testProject})))
			return err
		}},
		"RunJob": {"application.jobs.run", func(s *application.Server) error {
			_, err := s.RunJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.RunJobRequest{ProjectId: testProject})))
			return err
		}},
		"DeleteJob": {"application.jobs.delete", func(s *application.Server) error {
			_, err := s.DeleteJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.DeleteJobRequest{ProjectId: testProject})))
			return err
		}},
		"GetJob": {"application.jobs.read", func(s *application.Server) error {
			_, err := s.GetJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.GetJobRequest{ProjectId: testProject})))
			return err
		}},
		"ListJobs": {"application.jobs.read", func(s *application.Server) error {
			_, err := s.ListJobs(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListJobsRequest{ProjectId: testProject})))
			return err
		}},
		"ListJobRuns": {"application.jobs.read", func(s *application.Server) error {
			_, err := s.ListJobRuns(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListJobRunsRequest{ProjectId: testProject})))
			return err
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange: denied, and separately allowed to learn which key was asked
			ops := &fakeJobOps{job: sampleJob()}
			denied := newJobServer(ops, authztest.NewDenyAllPermissionChecker())

			// Act
			err := tc.call(denied)

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls, "the service must not be reached without permission")
			allow := authztest.NewAllowAllPermissionChecker()
			_ = tc.call(newJobServer(ops, allow))
			require.Equal(t, tc.key, allow.GotPermissionKey)
			require.Equal(t, testProject, allow.GotProjectID)
		})
	}
}

func TestServer_GetListUpdateDeleteAndRunJob_ForwardAndTranslate(t *testing.T) {
	// Arrange
	ctx := context.Background()
	ops := &fakeJobOps{job: sampleJob(), list: []paasv1beta1.Job{*sampleJob()}, next: "tok", name: testJobID + "-abcde12345"}
	s := newJobServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act & Assert
	got, err := s.GetJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.GetJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))
	require.NoError(t, err)
	require.Equal(t, testJobID, got.GetJobId())
	require.Equal(t, [3]string{testProject, testEnvID, testJobID}, [3]string{ops.gotProject, ops.gotEnv, ops.gotJobID})

	list, err := s.ListJobs(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListJobsRequest{ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 5, PageToken: "t0", Name: "migrate"})))
	require.NoError(t, err)
	require.Len(t, list.GetJobs(), 1)
	require.Equal(t, "tok", list.GetNextPageToken())
	require.Equal(t, 5, ops.gotSize)
	require.Equal(t, "t0", ops.gotToken)
	require.Equal(t, "migrate", ops.gotName)

	_, err = s.UpdateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateJobRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID,
		Resource: &applicationv1.Job{Settings: &applicationv1.JobSettings{DisplayName: "renamed"}, Etag: "7"}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"settings.display_name"}},
	})))
	require.NoError(t, err)
	require.Equal(t, testJobID, ops.gotUpdate.JobID)
	require.Equal(t, "renamed", ops.gotUpdate.Resource.GetSettings().GetDisplayName())
	require.Equal(t, "7", ops.gotUpdate.Resource.GetEtag())
	require.Equal(t, []string{"settings.display_name"}, ops.gotUpdate.UpdateMask.GetPaths())

	run, err := s.RunJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.RunJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))
	require.NoError(t, err)
	require.Equal(t, testJobID+"-abcde12345", run.GetRunName())

	_, err = s.DeleteJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.DeleteJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))
	require.NoError(t, err)
	require.Equal(t, testJobID, ops.gotJobID)
}

func TestServer_ListJobRuns_MapsRuns(t *testing.T) {
	// Arrange
	start, done := time.Unix(100, 0), time.Unix(160, 0)
	ops := &fakeJobOps{runs: []application.JobRun{
		{Name: testJobID + "-a", JobID: testJobID, Trigger: paasv1beta1.JobTriggerManual, Phase: application.JobRunRunning, StartTime: &start},
		{Name: testJobID + "-b", JobID: testJobID, Trigger: paasv1beta1.JobTriggerSchedule, Phase: application.JobRunFailed, StartTime: &start, CompletionTime: &done, FailedPods: 2, Reason: "BackoffLimitExceeded"},
		{Name: testJobID + "-c", JobID: testJobID, Trigger: paasv1beta1.JobTriggerSchedule, Phase: application.JobRunSucceeded},
	}}
	s := newJobServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListJobRuns(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ListJobRunsRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))

	// Assert
	require.NoError(t, err)
	runs := resp.GetRuns()
	require.Len(t, runs, 3)
	require.Equal(t, applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_MANUAL, runs[0].GetTrigger())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, runs[0].GetStatus().GetPhase())
	require.Equal(t, int64(100), runs[0].GetStartTime().GetSeconds())
	require.Nil(t, runs[0].GetCompletionTime())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, runs[1].GetStatus().GetPhase())
	require.Equal(t, int32(2), runs[1].GetFailedPods())
	require.Equal(t, "BackoffLimitExceeded", runs[1].GetStatus().GetReason())
	require.Equal(t, applicationv1.JobRunTrigger_JOB_RUN_TRIGGER_SCHEDULE, runs[2].GetTrigger())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, runs[2].GetStatus().GetPhase())
}

func TestServer_JobRPCs_MapServiceErrorsToConnectCodes(t *testing.T) {
	cases := map[string]struct {
		err  error
		want connect.Code
	}{
		"job not found":       {application.ErrJobNotFound, connect.CodeNotFound},
		"environment missing": {envensure.ErrEnvironmentNotFound, connect.CodeNotFound},
		"build not found":     {application.ErrBuildNotFound, connect.CodeNotFound},
		"build not succeeded": {application.ErrBuildNotSucceeded, connect.CodeFailedPrecondition},
		"invalid argument":    {application.ErrInvalidArgument, connect.CodeInvalidArgument},
		"conflict":            {application.ErrConflict, connect.CodeAborted},
		"namespace not ready": {&envensure.NamespaceNotReadyError{Reason: "Pending"}, connect.CodeUnavailable},
		"unexpected":          {errors.New("boom: secret detail"), connect.CodeInternal},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s := newJobServer(&fakeJobOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			_, err := s.RunJob(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.RunJobRequest{ProjectId: testProject})))

			require.Equal(t, tc.want, connect.CodeOf(err))
			require.NotContains(t, err.Error(), "secret detail")
		})
	}
}

func TestServer_JobRPCs_AreUnimplementedWithoutAJobService(t *testing.T) {
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewAllowAllPermissionChecker())

	_, err := s.GetJob(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetJobRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

func TestServer_JobMutations_RecordAuditEvents(t *testing.T) {
	// Arrange
	ctx := context.Background()
	ops := &fakeJobOps{job: sampleJob(), name: testJobID + "-abcde12345"}
	rec := &captureRecorder{}
	s := newJobServer(ops, authztest.NewAllowAllPermissionChecker(), application.WithAuditRecorder(rec))

	// Act
	_, err1 := s.CreateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.CreateJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, Settings: &applicationv1.JobSettings{}})))
	_, err2 := s.UpdateJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.UpdateJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID, Resource: &applicationv1.Job{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"settings.schedule"}}})))
	_, err3 := s.RunJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.RunJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))
	_, err4 := s.DeleteJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.DeleteJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))
	_, err5 := s.GetJob(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.GetJobRequest{ProjectId: testProject, EnvironmentId: testEnvID, JobId: testJobID})))

	// Assert: four mutations recorded, the read is not
	for _, err := range []error{err1, err2, err3, err4, err5} {
		require.NoError(t, err)
	}
	require.Len(t, rec.events, 4)
	require.Equal(t, []string{"application.jobs.create", "application.jobs.update", "application.jobs.run", "application.jobs.delete"},
		[]string{rec.events[0].Action, rec.events[1].Action, rec.events[2].Action, rec.events[3].Action})
	for _, e := range rec.events {
		require.Equal(t, "job", e.ResourceType)
		require.Equal(t, testJobID, e.ResourceID)
		require.Equal(t, testProject, e.ProjectID)
	}
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(rec.events[2].Metadata), &meta))
	require.Equal(t, testJobID+"-abcde12345", meta["run_name"])
	require.Equal(t, testEnvID, meta["environment_id"])
}
