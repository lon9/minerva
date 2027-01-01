package platformadmin

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateAccessRequest submits an access request for roleID on projectID.
// The requester is always the caller themselves, resolved server-side from
// ForwardAuth headers - never a request field.
func (c *Client) CreateAccessRequest(ctx context.Context, projectID, requestedRoleID, reason string) (*iamv1.AccessRequest, error) {
	return c.admin.CreateAccessRequest(ctx, &iamv1.CreateAccessRequestRequest{
		ProjectId:       projectID,
		RequestedRoleId: requestedRoleID,
		Reason:          reason,
	})
}

// WithdrawAccessRequest withdraws the caller's own still-pending access
// request identified by accessRequestID.
func (c *Client) WithdrawAccessRequest(ctx context.Context, accessRequestID string) (*iamv1.AccessRequest, error) {
	return c.admin.WithdrawAccessRequest(ctx, &iamv1.WithdrawAccessRequestRequest{
		AccessRequestId: accessRequestID,
	})
}

// ListAccessRequests lazily iterates every access request across every
// Project - the Operator-wide queue (ADR-0023), not scoped to one Project.
func (c *Client) ListAccessRequests(ctx context.Context) iter.Seq2[*iamv1.AccessRequest, error] {
	return paging.All(func(pageToken string) ([]*iamv1.AccessRequest, string, error) {
		resp, err := c.admin.ListAccessRequests(ctx, &iamv1.ListPlatformAccessRequestsRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.AccessRequests, resp.NextPageToken, nil
	})
}
