package iam

import (
	"context"
	"iter"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateCustomRoleOption customises CreateCustomRole.
type CreateCustomRoleOption func(*iamv1.CreateCustomRoleRequest)

// WithRoleLabels sets the Role's labels. Only the reserved paas.dev/managed-by
// is accepted.
func WithRoleLabels(labels map[string]string) CreateCustomRoleOption {
	return func(req *iamv1.CreateCustomRoleRequest) { req.Labels = labels }
}

// CreateCustomRole creates a custom Role owned by projectID (basic/
// predefined roles are read-only - iam_admin.proto's comment on
// CreateCustomRole).
func (c *Client) CreateCustomRole(ctx context.Context, projectID, name string, permissionKeys []string, opts ...CreateCustomRoleOption) (*iamv1.Role, error) {
	req := &iamv1.CreateCustomRoleRequest{ProjectId: projectID, Name: name, PermissionKeys: permissionKeys}
	for _, opt := range opts {
		opt(req)
	}
	return c.admin.CreateCustomRole(ctx, req)
}

// UpdateCustomRole replaces the name and permission_keys of the custom Role
// identified by roleID. etag is the one read from the Role; a stale one fails
// with Aborted.
func (c *Client) UpdateCustomRole(ctx context.Context, roleID, name string, permissionKeys []string, etag string) (*iamv1.Role, error) {
	return c.admin.UpdateCustomRole(ctx, &iamv1.UpdateCustomRoleRequest{
		RoleId:     roleID,
		Resource:   &iamv1.Role{Name: name, PermissionKeys: permissionKeys, Etag: etag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name", "permission_keys"}},
	})
}

// UpdateCustomRolePermissions replaces the permission_keys of a custom Role and
// keeps its name. etag is the one read from the Role.
func (c *Client) UpdateCustomRolePermissions(ctx context.Context, roleID string, permissionKeys []string, etag string) (*iamv1.Role, error) {
	return c.admin.UpdateCustomRole(ctx, &iamv1.UpdateCustomRoleRequest{
		RoleId:     roleID,
		Resource:   &iamv1.Role{PermissionKeys: permissionKeys, Etag: etag},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"permission_keys"}},
	})
}

// DeleteCustomRole deletes the custom Role identified by roleID.
func (c *Client) DeleteCustomRole(ctx context.Context, roleID string) error {
	_, err := c.admin.DeleteCustomRole(ctx, &iamv1.DeleteCustomRoleRequest{RoleId: roleID})
	return err
}

// GetRole returns the Role identified by roleID.
func (c *Client) GetRole(ctx context.Context, roleID string) (*iamv1.Role, error) {
	return c.admin.GetRole(ctx, &iamv1.GetRoleRequest{RoleId: roleID})
}

// ListRoles lazily iterates Roles. An empty projectID returns only the
// global basic/predefined roles; a non-empty projectID additionally
// includes that Project's custom roles (iam_admin.proto's comment on
// ListRolesRequest).
func (c *Client) ListRoles(ctx context.Context, projectID string) iter.Seq2[*iamv1.Role, error] {
	return paging.All(func(pageToken string) ([]*iamv1.Role, string, error) {
		resp, err := c.admin.ListRoles(ctx, &iamv1.ListRolesRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Roles, resp.NextPageToken, nil
	})
}
