package iam

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListPermissions returns every registered permission (the catalog custom
// roles are built from). The catalog is not paginated.
func (c *Client) ListPermissions(ctx context.Context) ([]*iamv1.Permission, error) {
	resp, err := c.admin.ListPermissions(ctx, &iamv1.ListPermissionsRequest{})
	if err != nil {
		return nil, err
	}
	return resp.Permissions, nil
}

// ListAccessRequests lazily iterates the Operator access requests for
// projectID.
func (c *Client) ListAccessRequests(ctx context.Context, projectID string) iter.Seq2[*iamv1.AccessRequest, error] {
	return paging.All(func(pageToken string) ([]*iamv1.AccessRequest, string, error) {
		resp, err := c.admin.ListAccessRequests(ctx, &iamv1.ListAccessRequestsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.AccessRequests, resp.NextPageToken, nil
	})
}

// ApproveAccessRequest approves accessRequestID, which grants the requester
// the requested role in the Project. The decider is the caller.
func (c *Client) ApproveAccessRequest(ctx context.Context, accessRequestID string) (*iamv1.AccessRequest, error) {
	return c.admin.ApproveAccessRequest(ctx, &iamv1.ApproveAccessRequestRequest{AccessRequestId: accessRequestID})
}

// RejectAccessRequest rejects accessRequestID. The decider is the caller.
func (c *Client) RejectAccessRequest(ctx context.Context, accessRequestID string) (*iamv1.AccessRequest, error) {
	return c.admin.RejectAccessRequest(ctx, &iamv1.RejectAccessRequestRequest{AccessRequestId: accessRequestID})
}
