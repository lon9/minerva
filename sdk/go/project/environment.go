package project

import (
	"context"
	"iter"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateEnvironment creates the Environment described by req (ProjectId and
// Name, optionally the paas.dev/managed-by label).
func (c *Client) CreateEnvironment(ctx context.Context, req *projectv1.CreateEnvironmentRequest) (*projectv1.Environment, error) {
	return c.svc.CreateEnvironment(ctx, req)
}

// ListEnvironments lazily iterates every Environment owned by projectID.
func (c *Client) ListEnvironments(ctx context.Context, projectID string) iter.Seq2[*projectv1.Environment, error] {
	return paging.All(func(pageToken string) ([]*projectv1.Environment, string, error) {
		resp, err := c.svc.ListEnvironments(ctx, &projectv1.ListEnvironmentsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Environments, resp.NextPageToken, nil
	})
}

// UpdateEnvironment changes the fields of req.Resource named in req.UpdateMask and
// returns the Environment. Only "name" can be changed. It fails with AlreadyExists
// when another Environment of the Project has that name. A non-empty
// req.Resource.Etag makes the call fail with Aborted when the Environment changed
// since that version was read.
func (c *Client) UpdateEnvironment(ctx context.Context, req *projectv1.UpdateEnvironmentRequest) (*projectv1.Environment, error) {
	return c.svc.UpdateEnvironment(ctx, req)
}

// DeleteEnvironment deletes the Environment identified by environmentID under projectID.
func (c *Client) DeleteEnvironment(ctx context.Context, projectID, environmentID string) error {
	_, err := c.svc.DeleteEnvironment(ctx, &projectv1.DeleteEnvironmentRequest{ProjectId: projectID, EnvironmentId: environmentID})
	return err
}

// GetEnvironment returns the Environment identified by environmentID under projectID.
func (c *Client) GetEnvironment(ctx context.Context, projectID, environmentID string) (*projectv1.Environment, error) {
	return c.svc.GetEnvironment(ctx, &projectv1.GetEnvironmentRequest{ProjectId: projectID, EnvironmentId: environmentID})
}
