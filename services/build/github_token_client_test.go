package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/build"
)

type fakePlatformClient struct {
	resp *applicationv1.MintGitHubInstallationTokenResponse
	err  error

	got *applicationv1.MintGitHubInstallationTokenRequest
}

func (f *fakePlatformClient) MintGitHubInstallationToken(_ context.Context, in *applicationv1.MintGitHubInstallationTokenRequest, _ ...grpc.CallOption) (*applicationv1.MintGitHubInstallationTokenResponse, error) {
	f.got = in
	return f.resp, f.err
}

func TestApplicationGitHubTokens_returnsTheTokenForTheNamedCredential(t *testing.T) {
	fake := &fakePlatformClient{resp: &applicationv1.MintGitHubInstallationTokenResponse{Token: "ghs_tok"}}

	token, err := build.NewApplicationGitHubTokens(fake).MintGitHubToken(context.Background(), "proj-1", "env-1", "gcr-aaaaaaaaaa")

	require.NoError(t, err)
	require.Equal(t, "ghs_tok", token)
	require.Equal(t, "proj-1", fake.got.GetProjectId())
	require.Equal(t, "env-1", fake.got.GetEnvironmentId())
	require.Equal(t, "gcr-aaaaaaaaaa", fake.got.GetGitCredentialId())
}

func TestApplicationGitHubTokens_permanentAnswersFailTheBuildAndTransientOnesRetry(t *testing.T) {
	permanent := []codes.Code{codes.NotFound, codes.FailedPrecondition, codes.InvalidArgument, codes.PermissionDenied}
	for _, code := range permanent {
		t.Run(code.String(), func(t *testing.T) {
			fake := &fakePlatformClient{err: status.Error(code, "installation is suspended")}

			_, err := build.NewApplicationGitHubTokens(fake).MintGitHubToken(context.Background(), "p", "e", "c")

			var unavailable *build.GitHubTokenUnavailableError
			require.True(t, errors.As(err, &unavailable), "%v", err)
			require.Contains(t, unavailable.Message, "installation is suspended")
		})
	}
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.Internal} {
		t.Run(code.String(), func(t *testing.T) {
			fake := &fakePlatformClient{err: status.Error(code, "try later")}

			_, err := build.NewApplicationGitHubTokens(fake).MintGitHubToken(context.Background(), "p", "e", "c")

			var unavailable *build.GitHubTokenUnavailableError
			require.Error(t, err)
			require.False(t, errors.As(err, &unavailable), "a transient failure must not fail the Build")
		})
	}
}

func TestApplicationGitHubTokens_anEmptyTokenIsAnError(t *testing.T) {
	fake := &fakePlatformClient{resp: &applicationv1.MintGitHubInstallationTokenResponse{}}

	_, err := build.NewApplicationGitHubTokens(fake).MintGitHubToken(context.Background(), "p", "e", "c")

	require.Error(t, err)
}
