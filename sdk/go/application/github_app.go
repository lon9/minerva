package application

import (
	"context"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// GetGitHubInstallURL returns the GitHub URL where a user installs the platform's
// GitHub App for the Project. The state it carries is bound to the calling
// principal and expires after 10 minutes.
func (c *Client) GetGitHubInstallURL(ctx context.Context, projectID string) (string, error) {
	resp, err := c.githubApp.GetGitHubInstallUrl(ctx, &applicationv1.GetGitHubInstallUrlRequest{ProjectId: projectID})
	if err != nil {
		return "", err
	}
	return resp.InstallUrl, nil
}

// CompleteGitHubInstallation links the installation GitHub redirected back with
// to the Project. The parameters are the redirect's installation_id, code and
// state, unchanged.
func (c *Client) CompleteGitHubInstallation(ctx context.Context, req *applicationv1.CompleteGitHubInstallationRequest) (*applicationv1.GitHubInstallation, error) {
	return c.githubApp.CompleteGitHubInstallation(ctx, req)
}

// ListGitHubInstallations returns the installations linked to the Project.
func (c *Client) ListGitHubInstallations(ctx context.Context, projectID string) ([]*applicationv1.GitHubInstallation, error) {
	resp, err := c.githubApp.ListGitHubInstallations(ctx, &applicationv1.ListGitHubInstallationsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Installations, nil
}

// DeleteGitHubInstallation unlinks the installation from the Project. The
// installation itself stays on GitHub.
func (c *Client) DeleteGitHubInstallation(ctx context.Context, projectID string, installationID int64) error {
	_, err := c.githubApp.DeleteGitHubInstallation(ctx, &applicationv1.DeleteGitHubInstallationRequest{ProjectId: projectID, GithubInstallationId: installationID})
	return err
}

// ListGitHubRepositories returns the repositories a linked installation can reach.
func (c *Client) ListGitHubRepositories(ctx context.Context, projectID string, installationID int64) ([]*applicationv1.GitHubRepository, error) {
	resp, err := c.githubApp.ListGitHubRepositories(ctx, &applicationv1.ListGitHubRepositoriesRequest{ProjectId: projectID, GithubInstallationId: installationID})
	if err != nil {
		return nil, err
	}
	return resp.Repositories, nil
}
