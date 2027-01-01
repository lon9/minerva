package iam

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// GetCurrentUser returns the User for the caller's own credentials
// (iam_admin.proto's GetCurrentUser).
func (c *Client) GetCurrentUser(ctx context.Context) (*iamv1.User, error) {
	return c.admin.GetCurrentUser(ctx, &iamv1.GetCurrentUserRequest{})
}

// ListUsers lazily iterates the members of organizationID, hiding
// page_token/page_size (design doc 8.1 章). Users outside that Organization are
// never returned, and the caller must be a member of it.
func (c *Client) ListUsers(ctx context.Context, organizationID string) iter.Seq2[*iamv1.User, error] {
	return paging.All(func(pageToken string) ([]*iamv1.User, string, error) {
		resp, err := c.admin.ListUsers(ctx, &iamv1.ListUsersRequest{OrganizationId: organizationID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Users, resp.NextPageToken, nil
	})
}
