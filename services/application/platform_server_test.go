package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/githubapp"
	"github.com/lon9/minerva/pkg/kubeclient"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeApplicationGetter struct {
	err error

	gotProjectID, gotEnvironmentID, gotApplicationID string
}

func (f *fakeApplicationGetter) GetApplication(_ context.Context, projectID, environmentID, applicationID string) (*paasv1beta1.Application, error) {
	f.gotProjectID, f.gotEnvironmentID, f.gotApplicationID = projectID, environmentID, applicationID
	if f.err != nil {
		return nil, f.err
	}
	return &paasv1beta1.Application{}, nil
}

func verifyRequest(projectID, environmentID, applicationID string) *applicationv1.VerifyApplicationOwnershipRequest {
	return &applicationv1.VerifyApplicationOwnershipRequest{ProjectId: projectID, EnvironmentId: environmentID, ApplicationId: applicationID}
}

func TestPlatformServer_VerifyApplicationOwnership_SucceedsWhenApplicationBelongsToProject(t *testing.T) {
	// Arrange
	getter := &fakeApplicationGetter{}
	s := application.NewPlatformServer(getter)

	// Act
	_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, kubeclient.WithCluster(context.Background(), "default"), trustedRequest(verifyRequest("proj-1", "env-1", "app-1"))))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1", getter.gotProjectID)
	require.Equal(t, "env-1", getter.gotEnvironmentID)
	require.Equal(t, "app-1", getter.gotApplicationID)
}

func TestPlatformServer_VerifyApplicationOwnership_RejectsCallerThatIsNotATrustedSystemService(t *testing.T) {
	// Arrange: a tenant user must never be able to probe applications through this RPC.
	getter := &fakeApplicationGetter{}
	s := application.NewPlatformServer(getter)
	req := verifyRequest("proj-1", "env-1", "app-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Error(t, err)
	require.Empty(t, getter.gotApplicationID, "the lookup must not run for an untrusted caller")
}

func TestPlatformServer_VerifyApplicationOwnership_RejectsRequestWithoutIdentityHeaders(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{})

	// Act
	_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, context.Background(), verifyRequest("proj-1", "env-1", "app-1")))

	// Assert
	require.Error(t, err)
}

func TestPlatformServer_VerifyApplicationOwnership_ReportsMissingApplicationOrEnvironmentAsNotFound(t *testing.T) {
	for name, lookupErr := range map[string]error{
		"application missing": application.ErrApplicationNotFound,
		"environment missing": envensure.ErrEnvironmentNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := application.NewPlatformServer(&fakeApplicationGetter{err: lookupErr})

			// Act
			_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyRequest("proj-1", "env-1", "app-1"))))

			// Assert
			require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
		})
	}
}

func TestPlatformServer_VerifyApplicationOwnership_ReportsInvalidIDsAsInvalidArgument(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{err: application.ErrInvalidArgument})

	// Act
	_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyRequest("proj-1", "env-1", "not valid"))))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestPlatformServer_VerifyApplicationOwnership_ReturnsTheClusterTheRequestIsRoutedTo(t *testing.T) {
	// Arrange: application-admin's cluster interceptor puts the Project's
	// workload cluster in the context (ADR-0097).
	s := application.NewPlatformServer(&fakeApplicationGetter{})
	ctx := kubeclient.WithCluster(context.Background(), "west")

	// Act
	resp, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, ctx, trustedRequest(verifyRequest("proj-1", "env-1", "app-1"))))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", resp.GetClusterId())
}

func TestPlatformServer_VerifyApplicationOwnership_FailsWhenTheClusterCannotBeResolved(t *testing.T) {
	// Arrange: no cluster in the context, so IAM would have no issuer to bind to.
	s := application.NewPlatformServer(&fakeApplicationGetter{})

	// Act
	_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, context.Background(), trustedRequest(verifyRequest("proj-1", "env-1", "app-1"))))

	// Assert
	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

type fakeCredentialGetter struct {
	gc  *paasv1beta1.GitCredential
	err error

	gotProject, gotEnvironment, gotID string
}

func (f *fakeCredentialGetter) GetGitCredential(_ context.Context, projectID, environmentID, id string) (*paasv1beta1.GitCredential, error) {
	f.gotProject, f.gotEnvironment, f.gotID = projectID, environmentID, id
	return f.gc, f.err
}

type fakeTokenMinter struct {
	tok githubapp.Token
	err error

	gotProject string
}

func (f *fakeTokenMinter) MintToken(_ context.Context, projectID string, _ *paasv1beta1.GitCredential) (githubapp.Token, error) {
	f.gotProject = projectID
	return f.tok, f.err
}

func mintRequest() *applicationv1.MintGitHubInstallationTokenRequest {
	return &applicationv1.MintGitHubInstallationTokenRequest{ProjectId: "proj-1", EnvironmentId: "env-1", GitCredentialId: "gcr-aaaaaaaaaa"}
}

// westContext is what application-admin's cluster interceptor gives a request about a Project
// on the cluster "west" (ADR-0097).
func westContext() context.Context { return kubeclient.WithCluster(context.Background(), "west") }

// buildRequest is a mint request from the trusted service account registered as serviceName.
func buildRequest(serviceName string) *applicationv1.MintGitHubInstallationTokenRequest {
	req := trustedRequest(mintRequest())
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalServiceName, serviceName)
	return req
}

func TestPlatformServer_MintGitHubInstallationToken_ReturnsTheTokenForTheCredentialInTheProject(t *testing.T) {
	// Arrange
	creds := &fakeCredentialGetter{gc: githubAppCredential()}
	minter := &fakeTokenMinter{tok: githubapp.Token{Value: "ghs_tok", ExpiresAt: time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC)}}
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithGitHubTokens(creds, minter))

	// Act
	resp, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), buildRequest("build")))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "ghs_tok", resp.GetToken())
	require.Equal(t, time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC), resp.GetExpireTime().AsTime())
	require.Equal(t, [3]string{"proj-1", "env-1", "gcr-aaaaaaaaaa"}, [3]string{creds.gotProject, creds.gotEnvironment, creds.gotID})
	require.Equal(t, "proj-1", minter.gotProject)
}

func TestPlatformServer_MintGitHubInstallationToken_RejectsCallersThatAreNotTrustedSystemServices(t *testing.T) {
	// Arrange: a tenant user must never be able to mint a token.
	minter := &fakeTokenMinter{}
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithGitHubTokens(&fakeCredentialGetter{gc: githubAppCredential()}, minter))
	req := mintRequest()
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, minter.gotProject)
}

func TestPlatformServer_MintGitHubInstallationToken_WithoutGitHubAppIsFailedPrecondition(t *testing.T) {
	s := application.NewPlatformServer(&fakeApplicationGetter{})

	_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), buildRequest("build")))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestPlatformServer_MintGitHubInstallationToken_MapsFailuresToCodesTheBuildDecidesOn(t *testing.T) {
	cases := map[string]struct {
		credErr, mintErr error
		want             connect.Code
	}{
		"credential missing":           {credErr: application.ErrGitCredentialNotFound, want: connect.CodeNotFound},
		"installation not linked":      {mintErr: application.ErrGitHubInstallationNotFound, want: connect.CodeNotFound},
		"installation suspended":       {mintErr: application.ErrGitHubInstallationUnavailable, want: connect.CodeFailedPrecondition},
		"github outage retries":        {mintErr: application.ErrGitHubTemporarilyUnavailable, want: connect.CodeUnavailable},
		"not a github-app credential":  {mintErr: application.ErrInvalidArgument, want: connect.CodeInvalidArgument},
		"unexpected error is internal": {mintErr: errors.New("boom"), want: connect.CodeInternal},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			creds := &fakeCredentialGetter{gc: githubAppCredential(), err: tc.credErr}
			s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithGitHubTokens(creds, &fakeTokenMinter{err: tc.mintErr}))

			_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), buildRequest("build")))

			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestPlatformServer_MintGitHubInstallationToken_ConfinesAWorkloadClusterToItsOwnProjects(t *testing.T) {
	cases := map[string]struct {
		serviceName string
		want        connect.Code
	}{
		"platform side build serves every cluster": {serviceName: "build", want: 0},
		"own cluster's account":                    {serviceName: "build-west", want: 0},
		"another cluster's account":                {serviceName: "build-east", want: connect.CodeNotFound},
		"group-only account":                       {serviceName: "", want: connect.CodeNotFound},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			minter := &fakeTokenMinter{tok: githubapp.Token{Value: "ghs_tok"}}
			s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithGitHubTokens(&fakeCredentialGetter{gc: githubAppCredential()}, minter))

			// Act
			_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, westContext(), buildRequest(tc.serviceName)))

			// Assert
			if tc.want == 0 {
				require.NoError(t, err)
				return
			}
			require.Equal(t, tc.want, connect.CodeOf(err))
			require.Empty(t, minter.gotProject, "no token is minted for another cluster's Project")
		})
	}
}

func TestPlatformServer_MintGitHubInstallationToken_FailsWhenTheClusterCannotBeResolved(t *testing.T) {
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithGitHubTokens(&fakeCredentialGetter{gc: githubAppCredential()}, &fakeTokenMinter{}))

	_, err := s.MintGitHubInstallationToken(connecttest.WithRequest(t, context.Background(), buildRequest("build-west")))

	require.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestPlatformServer_VerifyApplicationOwnership_AdmitsAnOperator(t *testing.T) {
	// Arrange: a read-only check that does not use the caller's identity (ADR-0127)
	getter := &fakeApplicationGetter{}
	s := application.NewPlatformServer(getter)
	req := verifyRequest("proj-1", "env-1", "app-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "op-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")

	// Act
	_, err := s.VerifyApplicationOwnership(connecttest.WithRequest(t, kubeclient.WithCluster(context.Background(), "default"), req))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "app-1", getter.gotApplicationID)
}

type fakeEnvironmentReader struct {
	env *paasv1beta1.Environment
	err error
}

func (f fakeEnvironmentReader) Existing(context.Context, string, string) (*paasv1beta1.Environment, error) {
	return f.env, f.err
}

func TestPlatformServer_GetEnvironmentStatus(t *testing.T) {
	req := &applicationv1.GetEnvironmentStatusRequest{ProjectId: "proj-1", EnvironmentId: "env-1", ClusterId: "default"}
	tests := []struct {
		name       string
		reader     fakeEnvironmentReader
		wantReason string
		wantCode   connect.Code
	}{
		{name: "reports provisioning for an Environment without a CRD", reader: fakeEnvironmentReader{err: envensure.ErrCRDMissing}, wantReason: application.ReasonAwaitingProvisioning},
		{name: "reports the Orchestrator's failure", reader: fakeEnvironmentReader{env: envWithReady("False", "IsolationMissing", "no policy")}, wantReason: "IsolationMissing"},
		{name: "answers NOT_FOUND for a CRD of another Project", reader: fakeEnvironmentReader{err: envensure.ErrProjectMismatch}, wantCode: connect.CodeNotFound},
		{name: "hides a lookup failure behind INTERNAL", reader: fakeEnvironmentReader{err: errors.New("apiserver down")}, wantCode: connect.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentStatus(tt.reader))

			// Act
			resp, err := s.GetEnvironmentStatus(connecttest.WithRequest(t, context.Background(), trustedRequest(req)))

			// Assert
			if tt.wantCode != 0 {
				require.Equal(t, tt.wantCode, connect.CodeOf(err))
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.wantReason, resp.GetStatus().GetReason())
		})
	}
}

func TestPlatformServer_GetEnvironmentStatus_RequiresATrustedSystemService(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentStatus(fakeEnvironmentReader{}))

	// Act
	_, err := s.GetEnvironmentStatus(connecttest.WithRequest(t, context.Background(), &applicationv1.GetEnvironmentStatusRequest{}))

	// Assert
	require.Error(t, err)
}

func TestPlatformServer_GetEnvironmentStatus_RequiresTheClusterFromTheCaller(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{}, application.WithEnvironmentStatus(fakeEnvironmentReader{}))

	// Act
	_, err := s.GetEnvironmentStatus(connecttest.WithRequest(t, context.Background(), trustedRequest(&applicationv1.GetEnvironmentStatusRequest{ProjectId: "proj-1", EnvironmentId: "env-1"})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestPlatformServer_GetEnvironmentStatus_FailsPreconditionWhenNotConfigured(t *testing.T) {
	// Arrange
	s := application.NewPlatformServer(&fakeApplicationGetter{})

	// Act
	_, err := s.GetEnvironmentStatus(connecttest.WithRequest(t, context.Background(), trustedRequest(&applicationv1.GetEnvironmentStatusRequest{ClusterId: "default"})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
