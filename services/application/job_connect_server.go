package application

import (
	"context"

	"connectrpc.com/connect/v2"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// jobOps is the subset of *JobService the Connect handler needs.
type jobOps interface {
	CreateJob(ctx context.Context, in JobCreateInput) (*paasv1beta1.Job, error)
	GetJob(ctx context.Context, projectID, environmentID, jobID string) (*paasv1beta1.Job, error)
	ListJobs(ctx context.Context, projectID, environmentID, name string, pageSize int, pageToken string) ([]paasv1beta1.Job, string, error)
	UpdateJob(ctx context.Context, in JobUpdateInput) (*paasv1beta1.Job, error)
	DeleteJob(ctx context.Context, projectID, environmentID, jobID string) error
	RunJob(ctx context.Context, projectID, environmentID, jobID, requestID string) (string, error)
	ListJobRuns(ctx context.Context, projectID, environmentID, jobID string) ([]JobRun, error)
}

var _ applicationv1connect.JobServiceHandler = (*Server)(nil)

// WithJobs makes the Server also serve JobService from jobs. Without it every
// JobService RPC answers UNIMPLEMENTED.
func WithJobs(jobs jobOps) ServerOption {
	return func(s *Server) { s.jobs = jobs }
}

// authorizeJobs denies without permission first and only then reports that Jobs
// are not configured, so an unauthorised caller learns nothing about the deployment.
func (s *Server) authorizeJobs(ctx context.Context, projectID, permissionKey string) error {
	if err := s.requirePermission(ctx, projectID, permissionKey); err != nil {
		return err
	}
	if s.jobs == nil {
		return connect.NewError(connect.CodeUnimplemented, "application: jobs are not enabled on this server")
	}
	return nil
}

func (s *Server) CreateJob(ctx context.Context, req *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsCreate); err != nil {
		return nil, err
	}
	if len(req.GetSettings().GetVolumes()) > 0 {
		if err := s.requireMountPermission(ctx, req.GetProjectId()); err != nil {
			return nil, err
		}
	}
	spec, err := jobSpecFromProto(req.GetSettings())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	spec.Name = req.GetName()
	job, err := s.jobs.CreateJob(ctx, JobCreateInput{ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), Spec: spec, Labels: req.GetLabels()})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionJobCreate, auditResourceJob, job.Name,
		jobEventMetadata(req.GetEnvironmentId(), job.Spec.DisplayName, ""))
	return jobToProto(job), nil
}

func (s *Server) GetJob(ctx context.Context, req *applicationv1.GetJobRequest) (*applicationv1.Job, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsRead); err != nil {
		return nil, err
	}
	job, err := s.jobs.GetJob(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetJobId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return jobToProto(job), nil
}

func (s *Server) ListJobs(ctx context.Context, req *applicationv1.ListJobsRequest) (*applicationv1.ListJobsResponse, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsRead); err != nil {
		return nil, err
	}
	jobs, next, err := s.jobs.ListJobs(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetName(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.Job, len(jobs))
	for i := range jobs {
		out[i] = jobToProto(&jobs[i])
	}
	return &applicationv1.ListJobsResponse{Jobs: out, NextPageToken: next}, nil
}

func (s *Server) UpdateJob(ctx context.Context, req *applicationv1.UpdateJobRequest) (*applicationv1.Job, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsUpdate); err != nil {
		return nil, err
	}
	if maskNames(req.GetUpdateMask().GetPaths(), "settings.volumes") || maskNames(req.GetUpdateMask().GetPaths(), "settings") {
		if len(req.GetResource().GetSettings().GetVolumes()) > 0 {
			if err := s.requireMountPermission(ctx, req.GetProjectId()); err != nil {
				return nil, err
			}
		}
	}
	job, err := s.jobs.UpdateJob(ctx, JobUpdateInput{
		ProjectID: req.GetProjectId(), EnvironmentID: req.GetEnvironmentId(), JobID: req.GetJobId(),
		Resource: req.GetResource(), UpdateMask: req.GetUpdateMask(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionJobUpdate, auditResourceJob, job.Name,
		jobEventMetadata(req.GetEnvironmentId(), job.Spec.DisplayName, ""))
	return jobToProto(job), nil
}

func (s *Server) DeleteJob(ctx context.Context, req *applicationv1.DeleteJobRequest) (*applicationv1.DeleteJobResponse, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsDelete); err != nil {
		return nil, err
	}
	if err := s.jobs.DeleteJob(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetJobId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionJobDelete, auditResourceJob, req.GetJobId(),
		jobEventMetadata(req.GetEnvironmentId(), "", ""))
	return &applicationv1.DeleteJobResponse{}, nil
}

// RunJob starts a workload, so it needs the write permission, like CreateJob.
func (s *Server) RunJob(ctx context.Context, req *applicationv1.RunJobRequest) (*applicationv1.RunJobResponse, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsRun); err != nil {
		return nil, err
	}
	runName, err := s.jobs.RunJob(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetJobId(), req.GetRequestId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordResourceEvent(ctx, req.GetProjectId(), auditActionJobRun, auditResourceJob, req.GetJobId(),
		jobEventMetadata(req.GetEnvironmentId(), "", runName))
	return &applicationv1.RunJobResponse{RunName: runName}, nil
}

func (s *Server) ListJobRuns(ctx context.Context, req *applicationv1.ListJobRunsRequest) (*applicationv1.ListJobRunsResponse, error) {
	if err := s.authorizeJobs(ctx, req.GetProjectId(), PermissionJobsRead); err != nil {
		return nil, err
	}
	runs, err := s.jobs.ListJobRuns(ctx, req.GetProjectId(), req.GetEnvironmentId(), req.GetJobId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*applicationv1.JobRun, len(runs))
	for i := range runs {
		out[i] = jobRunToProto(runs[i])
	}
	return &applicationv1.ListJobRunsResponse{Runs: out}, nil
}
