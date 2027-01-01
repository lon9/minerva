package platformadmin

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateInternalServiceAccount idempotently creates (or finds, by name) a
// ServiceAccount under the fixed internal Project (ADR-0025/0026). An empty
// name is rejected server-side.
func (c *Client) CreateInternalServiceAccount(ctx context.Context, name string) (*iamv1.CreateInternalServiceAccountResponse, error) {
	return c.admin.CreateInternalServiceAccount(ctx, &iamv1.CreateInternalServiceAccountRequest{Name: name})
}

// ListInternalServiceAccounts lazily iterates every ServiceAccount under the
// fixed internal Project, trusted or not (ADR-0026).
func (c *Client) ListInternalServiceAccounts(ctx context.Context) iter.Seq2[*iamv1.ServiceAccount, error] {
	return paging.All(func(pageToken string) ([]*iamv1.ServiceAccount, string, error) {
		resp, err := c.admin.ListInternalServiceAccounts(ctx, &iamv1.ListInternalServiceAccountsRequest{PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.ServiceAccounts, resp.NextPageToken, nil
	})
}

// RotateServiceAccountSecret reissues the given ServiceAccount's Hydra
// client_secret. Works for any ServiceAccount, not only ones under the
// internal Project (ADR-0043).
func (c *Client) RotateServiceAccountSecret(ctx context.Context, serviceAccountID string) (*iamv1.RotateServiceAccountSecretResponse, error) {
	return c.admin.RotateServiceAccountSecret(ctx, &iamv1.RotateServiceAccountSecretRequest{
		ServiceAccountId: serviceAccountID,
	})
}

// ListProjectServiceAccounts lazily iterates every ServiceAccount owned by
// projectID, unlike ListInternalServiceAccounts which is fixed to the internal
// Project. Returns no client credentials.
func (c *Client) ListProjectServiceAccounts(ctx context.Context, projectID string) iter.Seq2[*iamv1.ServiceAccount, error] {
	return paging.All(func(pageToken string) ([]*iamv1.ServiceAccount, string, error) {
		resp, err := c.admin.ListProjectServiceAccounts(ctx, &iamv1.ListProjectServiceAccountsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.ServiceAccounts, resp.NextPageToken, nil
	})
}
