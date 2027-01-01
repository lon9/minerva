package iam

import (
	"context"
	"iter"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateServiceAccountOption customises CreateServiceAccount.
type CreateServiceAccountOption func(*iamv1.CreateServiceAccountRequest)

// WithoutClientCredentials creates the ServiceAccount without issuing a static
// client_id/client_secret, for a workload that authenticates only through a
// WorkloadIdentityBinding (ADR-0063 Decision 4). The response then carries no
// ClientId or ClientSecret.
func WithoutClientCredentials() CreateServiceAccountOption {
	return func(req *iamv1.CreateServiceAccountRequest) { req.SkipClientCredentials = true }
}

// WithServiceAccountLabels sets the ServiceAccount's labels. Only the reserved
// paas.dev/managed-by is accepted, and only with WithoutClientCredentials.
func WithServiceAccountLabels(labels map[string]string) CreateServiceAccountOption {
	return func(req *iamv1.CreateServiceAccountRequest) { req.Labels = labels }
}

// CreateServiceAccount creates a ServiceAccount owned by projectID. The
// returned response's ClientSecret is shown only this once (iam_admin.proto
// comment on CreateServiceAccountResponse) - the CLI (design doc 6.2 章) is
// responsible for warning the user it won't be retrievable again. Pass
// WithoutClientCredentials to skip issuing one.
func (c *Client) CreateServiceAccount(ctx context.Context, projectID, name string, opts ...CreateServiceAccountOption) (*iamv1.CreateServiceAccountResponse, error) {
	req := &iamv1.CreateServiceAccountRequest{ProjectId: projectID, Name: name}
	for _, opt := range opts {
		opt(req)
	}
	return c.admin.CreateServiceAccount(ctx, req)
}

// GetServiceAccount returns the ServiceAccount identified by
// serviceAccountID.
func (c *Client) GetServiceAccount(ctx context.Context, serviceAccountID string) (*iamv1.ServiceAccount, error) {
	return c.admin.GetServiceAccount(ctx, &iamv1.GetServiceAccountRequest{ServiceAccountId: serviceAccountID})
}

// ListServiceAccounts lazily iterates every ServiceAccount owned by
// projectID.
func (c *Client) ListServiceAccounts(ctx context.Context, projectID string) iter.Seq2[*iamv1.ServiceAccount, error] {
	return paging.All(func(pageToken string) ([]*iamv1.ServiceAccount, string, error) {
		resp, err := c.admin.ListServiceAccounts(ctx, &iamv1.ListServiceAccountsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.ServiceAccounts, resp.NextPageToken, nil
	})
}

// DeleteServiceAccount deletes the ServiceAccount identified by
// serviceAccountID.
func (c *Client) DeleteServiceAccount(ctx context.Context, serviceAccountID string) error {
	_, err := c.admin.DeleteServiceAccount(ctx, &iamv1.DeleteServiceAccountRequest{ServiceAccountId: serviceAccountID})
	return err
}

// RotateServiceAccountKey regenerates the Hydra client_secret for
// serviceAccountID without recreating the ServiceAccount itself. Like
// CreateServiceAccount, the new secret is returned only this once.
func (c *Client) RotateServiceAccountKey(ctx context.Context, serviceAccountID string) (*iamv1.RotateServiceAccountKeyResponse, error) {
	return c.admin.RotateServiceAccountKey(ctx, &iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: serviceAccountID})
}
