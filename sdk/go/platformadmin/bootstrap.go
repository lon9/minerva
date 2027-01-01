package platformadmin

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// SeedIAMPermissions registers IAM's own permission_keys and grants them to
// the Owner basic role. Takes no parameters by design (ADR-0022 Decision
// 4): the additional read/write permission_keys and idempotency behavior
// are fixed server-side.
func (c *Client) SeedIAMPermissions(ctx context.Context) (*iamv1.SeedIAMPermissionsResponse, error) {
	return c.admin.SeedIAMPermissions(ctx, &iamv1.SeedIAMPermissionsRequest{})
}
