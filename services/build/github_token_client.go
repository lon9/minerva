package build

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// platformTokenMinter is the part of ApplicationPlatformServiceClient the client uses.
type platformTokenMinter interface {
	MintGitHubInstallationToken(ctx context.Context, in *applicationv1.MintGitHubInstallationTokenRequest, opts ...grpc.CallOption) (*applicationv1.MintGitHubInstallationTokenResponse, error)
}

// ApplicationGitHubTokens is the GitHubTokenMinter backed by Application
// Service's ApplicationPlatformService (ADR-0121). build-controller never holds
// the GitHub App's private key.
type ApplicationGitHubTokens struct{ client platformTokenMinter }

var _ GitHubTokenMinter = (*ApplicationGitHubTokens)(nil)

// NewApplicationGitHubTokens wraps an ApplicationPlatformService client.
func NewApplicationGitHubTokens(client platformTokenMinter) *ApplicationGitHubTokens {
	return &ApplicationGitHubTokens{client: client}
}

// MintGitHubToken asks Application Service for the credential's token. The
// answers that no retry changes become *GitHubTokenUnavailableError; transport
// failures and UNAVAILABLE stay plain errors so the Build is retried.
func (c *ApplicationGitHubTokens) MintGitHubToken(ctx context.Context, projectID, environmentID, gitCredentialID string) (string, error) {
	resp, err := c.client.MintGitHubInstallationToken(ctx, &applicationv1.MintGitHubInstallationTokenRequest{
		ProjectId: projectID, EnvironmentId: environmentID, GitCredentialId: gitCredentialID,
	})
	if err != nil {
		return "", classifyMintError(err)
	}
	if resp.GetToken() == "" {
		return "", errors.New("application service returned an empty installation token")
	}
	return resp.GetToken(), nil
}

func classifyMintError(err error) error {
	switch status.Code(err) {
	case codes.NotFound, codes.FailedPrecondition, codes.InvalidArgument, codes.PermissionDenied:
		return &GitHubTokenUnavailableError{Message: fmt.Sprintf("cannot mint a GitHub token: %s", status.Convert(err).Message())}
	}
	return err
}
