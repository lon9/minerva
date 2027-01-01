package platformadmin

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// RegisterPermission idempotently registers a permission_key under service with
// the PermissionTier that decides which basic roles receive it (ADR-0029).
// Meant to be called by a service's own startup/migration step, not by a
// human Operator (docs/design/operator-cli-sdk-design.md 6 章) - exposed here for
// SDK completeness only.
func (c *Client) RegisterPermission(ctx context.Context, service, permissionKey string, tier iamv1.PermissionTier) error {
	_, err := c.admin.RegisterPermission(ctx, &iamv1.RegisterPermissionRequest{
		Service:       service,
		PermissionKey: permissionKey,
		Tier:          tier,
	})
	return err
}

// RegisterPredefinedRole idempotently registers (or overwrites) a
// predefined role's permission set.
func (c *Client) RegisterPredefinedRole(ctx context.Context, name string, permissionKeys []string) (*iamv1.Role, error) {
	return c.admin.RegisterPredefinedRole(ctx, &iamv1.RegisterPredefinedRoleRequest{
		Name:           name,
		PermissionKeys: permissionKeys,
	})
}
