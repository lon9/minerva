package platformadmin

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// WhoAmI returns the caller's own User ID and whether they are a Platform
// Operator (ADR-0023).
func (c *Client) WhoAmI(ctx context.Context) (*iamv1.WhoAmIResponse, error) {
	return c.admin.WhoAmI(ctx, &iamv1.WhoAmIRequest{})
}

// GrantOperator appoints userID as a Platform Operator. Only an existing
// Operator may call this (requireOperator).
func (c *Client) GrantOperator(ctx context.Context, userID string) error {
	_, err := c.admin.GrantOperator(ctx, &iamv1.GrantOperatorRequest{UserId: userID})
	return err
}

// RevokeOperator revokes userID's Platform Operator status. Rejected
// server-side if it would leave zero registered Operators.
func (c *Client) RevokeOperator(ctx context.Context, userID string) error {
	_, err := c.admin.RevokeOperator(ctx, &iamv1.RevokeOperatorRequest{UserId: userID})
	return err
}

// ListOperators lazily iterates every registered Platform Operator's User ID.
func (c *Client) ListOperators(ctx context.Context) iter.Seq2[string, error] {
	return paging.All(func(pageToken string) ([]string, string, error) {
		resp, err := c.admin.ListOperators(ctx, &iamv1.ListOperatorsRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.UserIds, resp.NextPageToken, nil
	})
}

// CheckUser reports whether principalID belongs to a user. Organization Service
// calls it before adding an owner; trusted system services only.
func (c *Client) CheckUser(ctx context.Context, principalID string) (bool, error) {
	resp, err := c.admin.CheckUser(ctx, &iamv1.CheckUserRequest{PrincipalId: principalID})
	if err != nil {
		return false, err
	}
	return resp.GetIsUser(), nil
}

// GetAppliedProjectServices returns the version of the Project's enabled
// services that authorization has applied; found is false when it has none.
// Project Service reads it; trusted system services only.
func (c *Client) GetAppliedProjectServices(ctx context.Context, projectID string) (version int64, found bool, err error) {
	resp, err := c.admin.GetAppliedProjectServices(ctx, &iamv1.GetAppliedProjectServicesRequest{ProjectId: projectID})
	if err != nil {
		return 0, false, err
	}
	return resp.GetServicesVersion(), resp.GetFound(), nil
}

// RemovePrincipalFromOrganization removes the user's RoleBindings and group
// memberships from every Project the Organization owns (ADR-0139) and returns
// how many Projects changed. Organization Service calls it when it excludes a
// member; trusted system services only. Idempotent.
func (c *Client) RemovePrincipalFromOrganization(ctx context.Context, organizationID, principalID string) (int32, error) {
	resp, err := c.admin.RemovePrincipalFromOrganization(ctx, &iamv1.RemovePrincipalFromOrganizationRequest{
		OrganizationId: organizationID, PrincipalId: principalID,
	})
	if err != nil {
		return 0, err
	}
	return resp.GetAffectedProjectCount(), nil
}
