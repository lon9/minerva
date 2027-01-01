package application

import (
	"context"
	"time"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitApplication polls GetApplication every interval (poll.DefaultInterval when
// zero) until the Application is settled or blocked on the user. One without an
// active Release settles as STOPPED. It is returned without an error even when
// it FAILED. It stops with ctx's error if ctx ends first.
func (c *Client) WaitApplication(ctx context.Context, projectID, environmentID, applicationID string, interval time.Duration) (*applicationv1.Application, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*applicationv1.Application, error) {
			return c.GetApplication(ctx, projectID, environmentID, applicationID)
		},
		func(a *applicationv1.Application) bool {
			return status.Settled(a.GetStatus()) || status.Blocked(a.GetStatus())
		})
}

// jobStuckReasons leave a Job in progress until the user changes something.
var jobStuckReasons = map[string]bool{"ConfigNotFound": true, "ImageUnavailable": true}

// WaitJob polls GetJob like WaitApplication until the Job is settled or blocked,
// which includes a missing Config or image.
func (c *Client) WaitJob(ctx context.Context, projectID, environmentID, jobID string, interval time.Duration) (*applicationv1.Job, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*applicationv1.Job, error) {
			return c.GetJob(ctx, projectID, environmentID, jobID)
		},
		func(j *applicationv1.Job) bool {
			s := j.GetStatus()
			return status.Settled(s) || status.Blocked(s) || jobStuckReasons[s.GetReason()]
		})
}
