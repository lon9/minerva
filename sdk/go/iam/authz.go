package iam

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// CheckPermission reports whether principal holds permissionKey within
// projectID (iam_authz.proto's CheckPermission; mainly for CLI/SDK
// debugging and audit use - design doc Phase 3 checklist).
func (c *Client) CheckPermission(ctx context.Context, projectID string, principal *iamv1.Principal, permissionKey string) (bool, error) {
	resp, err := c.authz.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId:     projectID,
		Principal:     principal,
		PermissionKey: permissionKey,
	})
	if err != nil {
		return false, err
	}
	return resp.Allowed, nil
}

// CheckPermissions batches CheckPermission over permissionKeys for the same
// projectID/principal, returning a permission_key -> allowed map.
func (c *Client) CheckPermissions(ctx context.Context, projectID string, principal *iamv1.Principal, permissionKeys []string) (map[string]bool, error) {
	resp, err := c.authz.CheckPermissions(ctx, &iamv1.CheckPermissionsRequest{
		ProjectId:      projectID,
		Principal:      principal,
		PermissionKeys: permissionKeys,
	})
	if err != nil {
		return nil, err
	}
	return resp.Allowed, nil
}

// ListEffectivePermissions returns every permission_key principal holds
// within projectID.
func (c *Client) ListEffectivePermissions(ctx context.Context, projectID string, principal *iamv1.Principal) ([]string, error) {
	resp, err := c.authz.ListEffectivePermissions(ctx, &iamv1.ListEffectivePermissionsRequest{
		ProjectId: projectID,
		Principal: principal,
	})
	if err != nil {
		return nil, err
	}
	return resp.PermissionKeys, nil
}
