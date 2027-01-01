package platformadmin

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// GrantProjectAdminRole binds the "admin" basic role on projectID to principal
// (ADR-0031). Trusted system service only: the Project Service calls it with
// its own ServiceAccount credentials, so an Operator credential is refused.
// The admin role is resolved server-side, so no role id is passed.
func (c *Client) GrantProjectAdminRole(ctx context.Context, projectID string, principal *iamv1.Principal) (*iamv1.RoleBinding, error) {
	return c.admin.GrantProjectAdminRole(ctx, &iamv1.GrantProjectAdminRoleRequest{
		ProjectId: projectID,
		Principal: principal,
	})
}
