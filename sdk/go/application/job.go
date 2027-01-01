package application

import (
	"context"
	"iter"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateJob creates a Job in the Environment named by req. Like
// CreateApplication it retries UNAVAILABLE (Namespace not created yet).
func (c *Client) CreateJob(ctx context.Context, req *applicationv1.CreateJobRequest) (*applicationv1.Job, error) {
	return createRetryingUnavailable(ctx, c, func() (*applicationv1.Job, error) { return c.jobs.CreateJob(ctx, req) })
}

// GetJob returns the Job identified by jobID.
func (c *Client) GetJob(ctx context.Context, projectID, environmentID, jobID string) (*applicationv1.Job, error) {
	return c.jobs.GetJob(ctx, &applicationv1.GetJobRequest{ProjectId: projectID, EnvironmentId: environmentID, JobId: jobID})
}

// ListJobs lazily iterates every Job in the Environment.
func (c *Client) ListJobs(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.Job, error] {
	return paging.All(func(pageToken string) ([]*applicationv1.Job, string, error) {
		resp, err := c.jobs.ListJobs(ctx, &applicationv1.ListJobsRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Jobs, resp.NextPageToken, nil
	})
}

// UpdateJob changes only the fields named in req.UpdateMask, taken from req.Resource.
func (c *Client) UpdateJob(ctx context.Context, req *applicationv1.UpdateJobRequest) (*applicationv1.Job, error) {
	return c.jobs.UpdateJob(ctx, req)
}

// DeleteJob permanently deletes the Job.
func (c *Client) DeleteJob(ctx context.Context, projectID, environmentID, jobID string) error {
	_, err := c.jobs.DeleteJob(ctx, &applicationv1.DeleteJobRequest{ProjectId: projectID, EnvironmentId: environmentID, JobId: jobID})
	return err
}

// RunJobOption customises RunJob.
type RunJobOption func(*applicationv1.RunJobRequest)

// WithRunRequestID makes RunJob safe to retry: a repeat with the same id returns
// the run of the first call instead of starting another (at most 128 characters).
func WithRunRequestID(id string) RunJobOption {
	return func(req *applicationv1.RunJobRequest) { req.RequestId = id }
}

// RunJob requests one run of the Job now and returns the run's name. The run
// starts asynchronously; follow it with ListJobRuns.
func (c *Client) RunJob(ctx context.Context, projectID, environmentID, jobID string, opts ...RunJobOption) (string, error) {
	req := &applicationv1.RunJobRequest{ProjectId: projectID, EnvironmentId: environmentID, JobId: jobID}
	for _, opt := range opts {
		opt(req)
	}
	resp, err := c.jobs.RunJob(ctx, req)
	if err != nil {
		return "", err
	}
	return resp.RunName, nil
}

// ListJobRuns returns the Job's recent runs, newest first.
func (c *Client) ListJobRuns(ctx context.Context, projectID, environmentID, jobID string) ([]*applicationv1.JobRun, error) {
	resp, err := c.jobs.ListJobRuns(ctx, &applicationv1.ListJobRunsRequest{ProjectId: projectID, EnvironmentId: environmentID, JobId: jobID})
	if err != nil {
		return nil, err
	}
	return resp.Runs, nil
}
