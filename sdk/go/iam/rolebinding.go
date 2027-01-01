package iam

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateRoleBinding binds principal to roleID, scoped to projectID.
func (c *Client) CreateRoleBinding(ctx context.Context, projectID string, principal *iamv1.Principal, roleID string) (*iamv1.RoleBinding, error) {
	return c.admin.CreateRoleBinding(ctx, &iamv1.CreateRoleBindingRequest{
		ProjectId: projectID,
		Principal: principal,
		RoleId:    roleID,
	})
}

// DeleteRoleBinding deletes the RoleBinding identified by roleBindingID.
func (c *Client) DeleteRoleBinding(ctx context.Context, roleBindingID string) error {
	_, err := c.admin.DeleteRoleBinding(ctx, &iamv1.DeleteRoleBindingRequest{RoleBindingId: roleBindingID})
	return err
}

// ListRoleBindings lazily iterates every RoleBinding scoped to projectID.
func (c *Client) ListRoleBindings(ctx context.Context, projectID string) iter.Seq2[*iamv1.RoleBinding, error] {
	return paging.All(func(pageToken string) ([]*iamv1.RoleBinding, string, error) {
		resp, err := c.admin.ListRoleBindings(ctx, &iamv1.ListRoleBindingsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.RoleBindings, resp.NextPageToken, nil
	})
}

// ListServiceAccountPermissions returns what the ServiceAccount may do in the
// Project, through its own RoleBindings and its Groups'. What other Projects
// give it is not included.
func (c *Client) ListServiceAccountPermissions(ctx context.Context, projectID, serviceAccountID string) (*iamv1.ListServiceAccountPermissionsResponse, error) {
	return c.admin.ListServiceAccountPermissions(ctx, &iamv1.ListServiceAccountPermissionsRequest{
		ProjectId:        projectID,
		ServiceAccountId: serviceAccountID,
	})
}
