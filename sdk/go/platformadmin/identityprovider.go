package platformadmin

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// CreateIdentityProvider registers a source=api login IdP (ADR-0120). The
// request's ClientSecret is write-only: the server encrypts it and never
// returns it.
func (c *Client) CreateIdentityProvider(ctx context.Context, req *iamv1.CreateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
	return c.admin.CreateIdentityProvider(ctx, req)
}

// UpdateIdentityProvider edits a source=api login IdP. An empty ClientSecret
// keeps the stored secret; source=config rows are rejected with
// FailedPrecondition.
func (c *Client) UpdateIdentityProvider(ctx context.Context, req *iamv1.UpdateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
	return c.admin.UpdateIdentityProvider(ctx, req)
}

// SetIdentityProviderEnabled enables or disables a login IdP (source=config
// rows included). Disabling the last enabled IdP is FailedPrecondition.
func (c *Client) SetIdentityProviderEnabled(ctx context.Context, id string, enabled bool) (*iamv1.IdentityProvider, error) {
	return c.admin.SetIdentityProviderEnabled(ctx, &iamv1.SetIdentityProviderEnabledRequest{IdentityProviderId: id, Enabled: enabled})
}

// DeleteIdentityProvider deletes a source=api login IdP. source=config rows
// and the last enabled IdP are FailedPrecondition.
func (c *Client) DeleteIdentityProvider(ctx context.Context, id string) error {
	_, err := c.admin.DeleteIdentityProvider(ctx, &iamv1.DeleteIdentityProviderRequest{IdentityProviderId: id})
	return err
}

// ListIdentityProviders returns every login IdP. The RPC is not paginated.
func (c *Client) ListIdentityProviders(ctx context.Context) ([]*iamv1.IdentityProvider, error) {
	resp, err := c.admin.ListIdentityProviders(ctx, &iamv1.ListIdentityProvidersRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetProviders(), nil
}
