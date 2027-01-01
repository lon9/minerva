package application

import (
	"context"
	"iter"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateApplication creates an Application in the Environment named by req.
// It retries UNAVAILABLE (Namespace not created yet) up to the configured
// attempts, then returns the last error.
func (c *Client) CreateApplication(ctx context.Context, req *applicationv1.CreateApplicationRequest) (*applicationv1.Application, error) {
	return createRetryingUnavailable(ctx, c, func() (*applicationv1.Application, error) { return c.svc.CreateApplication(ctx, req) })
}

// createRetryingUnavailable runs create, retrying while the server answers
// UNAVAILABLE (the Environment's Namespace is not there yet) up to the
// configured attempts, then returns the last error.
func createRetryingUnavailable[T any](ctx context.Context, c *Client, create func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	for attempt := 1; attempt <= c.createAttempts; attempt++ {
		out, err := create()
		if status.Code(err) != codes.Unavailable {
			return out, err
		}
		lastErr = err
		if attempt == c.createAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(c.createBackoff):
		}
	}
	return zero, lastErr
}

// GetApplication returns the Application identified by applicationID.
func (c *Client) GetApplication(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.Application, error) {
	return c.svc.GetApplication(ctx, &applicationv1.GetApplicationRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID,
	})
}

// ListApplications lazily iterates every Application in the Environment.
func (c *Client) ListApplications(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.Application, error] {
	return paging.All(func(pageToken string) ([]*applicationv1.Application, string, error) {
		resp, err := c.svc.ListApplications(ctx, &applicationv1.ListApplicationsRequest{
			ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken,
		})
		if err != nil {
			return nil, "", err
		}
		return resp.Applications, resp.NextPageToken, nil
	})
}

// UpdateApplication changes the fields of req.Resource named in
// req.UpdateMask (display_name, scaling, resources, auto_build, access_auth);
// every other field keeps its current value. name and kind are immutable. A
// non-empty req.Resource.Etag makes the call fail with Aborted when the
// Application changed since that version was read.
func (c *Client) UpdateApplication(ctx context.Context, req *applicationv1.UpdateApplicationRequest) (*applicationv1.Application, error) {
	return c.svc.UpdateApplication(ctx, req)
}

// SuspendApplication stops the Application's Pods (ADR-0086) while keeping
// its configuration; ResumeApplication restarts it.
func (c *Client) SuspendApplication(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.Application, error) {
	return c.svc.SuspendApplication(ctx, &applicationv1.SuspendApplicationRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID,
	})
}

// ResumeApplication restarts a suspended Application.
func (c *Client) ResumeApplication(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.Application, error) {
	return c.svc.ResumeApplication(ctx, &applicationv1.ResumeApplicationRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID,
	})
}

// DeleteApplication permanently deletes the Application.
func (c *Client) DeleteApplication(ctx context.Context, projectID, environmentID, applicationID string) error {
	_, err := c.svc.DeleteApplication(ctx, &applicationv1.DeleteApplicationRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID,
	})
	return err
}

// RotateWebhookSecret generates a new webhook secret for the Application,
// replacing any previous one, which stops verifying at once. The secret is
// only in this response and cannot be read again.
func (c *Client) RotateWebhookSecret(ctx context.Context, projectID, environmentID, applicationID string) (*applicationv1.RotateWebhookSecretResponse, error) {
	return c.svc.RotateWebhookSecret(ctx, &applicationv1.RotateWebhookSecretRequest{
		ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID,
	})
}

// SetAutoActivate turns automatic activation of Git-push Releases on or off for
// an Environment and returns the stored value.
func (c *Client) SetAutoActivate(ctx context.Context, projectID, environmentID string, enabled bool) (bool, error) {
	resp, err := c.svc.SetAutoActivate(ctx, &applicationv1.SetAutoActivateRequest{
		ProjectId: projectID, EnvironmentId: environmentID, AutoActivate: enabled,
	})
	if err != nil {
		return false, err
	}
	return resp.AutoActivate, nil
}

// GetAutoActivate returns whether automatic activation of Git-push Releases is
// on for an Environment. Off is the default.
func (c *Client) GetAutoActivate(ctx context.Context, projectID, environmentID string) (bool, error) {
	resp, err := c.svc.GetAutoActivate(ctx, &applicationv1.GetAutoActivateRequest{
		ProjectId: projectID, EnvironmentId: environmentID,
	})
	if err != nil {
		return false, err
	}
	return resp.AutoActivate, nil
}
