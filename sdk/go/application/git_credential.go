package application

import (
	"context"
	"iter"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateGitCredential registers a Git credential in the Environment named by
// req. Like CreateApplication it retries UNAVAILABLE (Namespace not created
// yet). The secret values are write-only: no method returns them.
func (c *Client) CreateGitCredential(ctx context.Context, req *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error) {
	return createRetryingUnavailable(ctx, c, func() (*applicationv1.GitCredential, error) { return c.gitCredentials.CreateGitCredential(ctx, req) })
}

// GetGitCredential returns the metadata of the credential identified by gitCredentialID.
func (c *Client) GetGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) (*applicationv1.GitCredential, error) {
	return c.gitCredentials.GetGitCredential(ctx, &applicationv1.GetGitCredentialRequest{ProjectId: projectID, EnvironmentId: environmentID, GitCredentialId: gitCredentialID})
}

// ListGitCredentials lazily iterates every Git credential in the Environment.
func (c *Client) ListGitCredentials(ctx context.Context, projectID, environmentID string) iter.Seq2[*applicationv1.GitCredential, error] {
	return paging.All(func(pageToken string) ([]*applicationv1.GitCredential, string, error) {
		resp, err := c.gitCredentials.ListGitCredentials(ctx, &applicationv1.ListGitCredentialsRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.GitCredentials, resp.NextPageToken, nil
	})
}

// DeleteGitCredential permanently deletes the credential and its secret values.
func (c *Client) DeleteGitCredential(ctx context.Context, projectID, environmentID, gitCredentialID string) error {
	_, err := c.gitCredentials.DeleteGitCredential(ctx, &applicationv1.DeleteGitCredentialRequest{ProjectId: projectID, EnvironmentId: environmentID, GitCredentialId: gitCredentialID})
	return err
}
