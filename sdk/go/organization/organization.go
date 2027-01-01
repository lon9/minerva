package organization

import (
	"context"
	"iter"

	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateOption sets an optional field of CreateOrganization.
type CreateOption func(*organizationv1.CreateOrganizationRequest)

// WithRequestID makes the create safe to retry: a repeat with the same id
// returns the Organization the first call created.
func WithRequestID(id string) CreateOption {
	return func(req *organizationv1.CreateOrganizationRequest) { req.RequestId = id }
}

// CreateOrganization creates an Organization named name. The caller becomes
// its first member with role "owner".
func (c *Client) CreateOrganization(ctx context.Context, name string, opts ...CreateOption) (*organizationv1.Organization, error) {
	req := &organizationv1.CreateOrganizationRequest{Name: name}
	for _, opt := range opts {
		opt(req)
	}
	return c.svc.CreateOrganization(ctx, req)
}

// GetOrganization returns the Organization identified by organizationID.
func (c *Client) GetOrganization(ctx context.Context, organizationID string) (*organizationv1.Organization, error) {
	return c.svc.GetOrganization(ctx, &organizationv1.GetOrganizationRequest{OrganizationId: organizationID})
}

// ListOrganizations lazily iterates every Organization the caller is a
// member of (organization.proto's ListOrganizationsRequest doc).
func (c *Client) ListOrganizations(ctx context.Context) iter.Seq2[*organizationv1.Organization, error] {
	return paging.All(func(pageToken string) ([]*organizationv1.Organization, string, error) {
		resp, err := c.svc.ListOrganizations(ctx, &organizationv1.ListOrganizationsRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Organizations, resp.NextPageToken, nil
	})
}
