package platformadmin

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// ListAllUsers lazily iterates every User on the platform regardless of
// Organization. Operator Console only (ADR-0023 scope); the tenant ListUsers
// returns only the caller's own Organization. Returns personal data (email).
func (c *Client) ListAllUsers(ctx context.Context) iter.Seq2[*iamv1.User, error] {
	return paging.All(func(pageToken string) ([]*iamv1.User, string, error) {
		resp, err := c.admin.ListAllUsers(ctx, &iamv1.ListAllUsersRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Users, resp.NextPageToken, nil
	})
}

// DeactivateUser deactivates userID (ADR-0139): the user cannot log in or
// refresh, IAM Authz denies them, and their Hydra sessions are revoked. An
// Operator cannot deactivate themselves. Idempotent.
func (c *Client) DeactivateUser(ctx context.Context, userID string) error {
	_, err := c.admin.DeactivateUser(ctx, &iamv1.DeactivateUserRequest{UserId: userID})
	return err
}

// ReactivateUser lets a deactivated user log in again (a fresh login is
// needed; revoked sessions do not come back). Idempotent.
func (c *Client) ReactivateUser(ctx context.Context, userID string) error {
	_, err := c.admin.ReactivateUser(ctx, &iamv1.ReactivateUserRequest{UserId: userID})
	return err
}
