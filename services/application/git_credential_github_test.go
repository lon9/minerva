package application_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/githubapp"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

type fakeRepositoryResolver struct {
	fullName string
	err      error

	gotProject                     string
	gotInstallation, gotRepository int64
}

func (f *fakeRepositoryResolver) ResolveRepository(_ context.Context, projectID string, installationID, repositoryID int64) (string, error) {
	f.gotProject, f.gotInstallation, f.gotRepository = projectID, installationID, repositoryID
	return f.fullName, f.err
}

func githubAppInput() application.GitCredentialCreateInput {
	return application.GitCredentialCreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, DisplayName: "acme/web",
		Type:   paasv1beta1.GitCredentialGitHubApp,
		GitHub: &application.GitHubRepositoryInput{InstallationID: 7, RepositoryID: 99},
	}
}

func TestGitCredentialService_Create_GitHubAppStoresNoSecretAndLabelsForWebhookLookup(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	resolver := &fakeRepositoryResolver{fullName: "acme/web"}
	s := application.NewGitCredentialService(c, newDirectory(), application.WithGitHubRepositories(resolver))

	// Act
	gc, err := s.CreateGitCredential(context.Background(), githubAppInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.GitCredentialGitHubApp, gc.Spec.Type)
	require.Equal(t, "github.com", gc.Spec.Host)
	require.Empty(t, gc.Spec.SecretRef)
	require.Equal(t, &paasv1beta1.GitCredentialGitHub{InstallationID: 7, RepositoryID: 99, RepositoryFullName: "acme/web"}, gc.Spec.GitHub)
	require.Equal(t, "7", gc.Labels[paasv1beta1.LabelGitHubInstallationID])
	require.Equal(t, "99", gc.Labels[paasv1beta1.LabelGitHubRepositoryID])
	require.Equal(t, testProject, resolver.gotProject)
	var secrets corev1.SecretList
	require.NoError(t, c.List(context.Background(), &secrets, client.InNamespace(testNS)))
	require.Empty(t, secrets.Items, "a github-app credential must not store a Secret")
}

func TestGitCredentialService_Create_GitHubAppRefusals(t *testing.T) {
	t.Run("not configured", func(t *testing.T) {
		s := newGitCredentialService(newClient(t, readyEnvironment(testProject)))

		_, err := s.CreateGitCredential(context.Background(), githubAppInput())

		require.ErrorIs(t, err, application.ErrGitHubNotConfigured)
	})
	t.Run("repository not reachable", func(t *testing.T) {
		c := newClient(t, readyEnvironment(testProject))
		resolver := &fakeRepositoryResolver{err: application.ErrGitHubInstallationNotFound}
		s := application.NewGitCredentialService(c, newDirectory(), application.WithGitHubRepositories(resolver))

		_, err := s.CreateGitCredential(context.Background(), githubAppInput())

		require.ErrorIs(t, err, application.ErrGitHubInstallationNotFound)
		var list paasv1beta1.GitCredentialList
		require.NoError(t, c.List(context.Background(), &list))
		require.Empty(t, list.Items)
	})
	invalid := map[string]func(*application.GitCredentialCreateInput){
		"no repository":      func(in *application.GitCredentialCreateInput) { in.GitHub = nil },
		"zero repository id": func(in *application.GitCredentialCreateInput) { in.GitHub.RepositoryID = 0 },
		"another host":       func(in *application.GitCredentialCreateInput) { in.Host = "gitlab.example.com" },
		"a secret value":     func(in *application.GitCredentialCreateInput) { in.Secret.Token = "ghp_x" },
	}
	for name, mutate := range invalid {
		t.Run(name, func(t *testing.T) {
			resolver := &fakeRepositoryResolver{fullName: "acme/web"}
			s := application.NewGitCredentialService(newClient(t, readyEnvironment(testProject)), newDirectory(), application.WithGitHubRepositories(resolver))
			in := githubAppInput()
			mutate(&in)

			_, err := s.CreateGitCredential(context.Background(), in)

			require.ErrorIs(t, err, application.ErrInvalidArgument)
			require.Zero(t, resolver.gotInstallation, "GitHub must not be consulted for invalid input")
		})
	}
}

func TestGitCredentialService_Create_RefusesGitHubRepositoryOnOtherTypes(t *testing.T) {
	s := newGitCredentialService(newClient(t, readyEnvironment(testProject)))

	_, err := s.CreateGitCredential(context.Background(), httpsTokenInput(func(in *application.GitCredentialCreateInput) {
		in.GitHub = &application.GitHubRepositoryInput{InstallationID: 7, RepositoryID: 99}
	}))

	require.ErrorIs(t, err, application.ErrInvalidArgument)
}

func TestGitCredentialService_Delete_GitHubAppCredentialNeedsNoSecret(t *testing.T) {
	gc := githubAppCredential()
	gc.Labels = map[string]string{paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID}
	c := newClient(t, readyEnvironment(testProject), gc)

	err := newGitCredentialService(c).DeleteGitCredential(context.Background(), testProject, testEnvID, gc.Name)

	require.NoError(t, err)
	err = c.Get(context.Background(), client.ObjectKeyFromObject(gc), &paasv1beta1.GitCredential{})
	require.True(t, apierrors.IsNotFound(err))
}

func TestServer_CreateGitCredential_GitHubAppTranslatesRepositoryBothWays(t *testing.T) {
	// Arrange
	gc := githubAppCredential()
	ops := &fakeGitCredentialOps{gc: gc}
	s := newGitCredentialServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateGitCredentialRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "acme/web",
		Type:             applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP,
		GithubRepository: &applicationv1.GitHubRepositoryRef{GithubInstallationId: 7, RepositoryId: 99},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.GitCredentialGitHubApp, ops.gotCreate.Type)
	require.Equal(t, &application.GitHubRepositoryInput{InstallationID: 7, RepositoryID: 99}, ops.gotCreate.GitHub)
	require.Equal(t, applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP, resp.GetType())
	require.EqualValues(t, 7, resp.GetGithubRepository().GetGithubInstallationId())
	require.Equal(t, "acme/web", resp.GetGithubRepository().GetRepositoryFullName())
}

// --- GitHubAppService Connect handlers ---

type fakeGitHubAppOps struct {
	err error

	gotPrincipal string
	gotProject   string
	installURL   string
	installation *paasv1beta1.GitHubInstallation
	repos        []githubapp.Repository
	movedFrom    string
}

func (f *fakeGitHubAppOps) InstallURL(_ context.Context, projectID, principalID string) (string, error) {
	f.gotProject, f.gotPrincipal = projectID, principalID
	return f.installURL, f.err
}
func (f *fakeGitHubAppOps) CompleteInstallation(_ context.Context, projectID, principalID string, _ int64, _, _ string) (*paasv1beta1.GitHubInstallation, string, error) {
	f.gotProject, f.gotPrincipal = projectID, principalID
	return f.installation, f.movedFrom, f.err
}
func (f *fakeGitHubAppOps) ListInstallations(context.Context, string) ([]paasv1beta1.GitHubInstallation, error) {
	if f.installation == nil {
		return nil, f.err
	}
	return []paasv1beta1.GitHubInstallation{*f.installation}, f.err
}
func (f *fakeGitHubAppOps) DeleteInstallation(context.Context, string, int64) error { return f.err }
func (f *fakeGitHubAppOps) ListRepositories(context.Context, string, int64) ([]githubapp.Repository, error) {
	return f.repos, f.err
}

func newGitHubAppServer(ops *fakeGitHubAppOps, authz *authztest.FakePermissionChecker) *application.Server {
	return application.NewServer(&fakeApplicationOps{}, authz, application.WithGitHubApp(ops))
}

func TestServer_GetGitHubInstallUrl_PassesTheCallerPrincipal(t *testing.T) {
	ops := &fakeGitHubAppOps{installURL: "https://github.example/install?state=s"}
	s := newGitHubAppServer(ops, authztest.NewAllowAllPermissionChecker())

	resp, err := s.GetGitHubInstallUrl(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetGitHubInstallUrlRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Equal(t, "https://github.example/install?state=s", resp.GetInstallUrl())
	require.Equal(t, "user-1", ops.gotPrincipal)
}

func TestServer_GitHubApp_DeniedCallerLearnsNothingAboutConfiguration(t *testing.T) {
	// Arrange: no ops (App not configured) and a caller without permission.
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewDenyAllPermissionChecker())

	_, err := s.GetGitHubInstallUrl(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetGitHubInstallUrlRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

func TestServer_GitHubApp_NotConfiguredIsFailedPrecondition(t *testing.T) {
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewAllowAllPermissionChecker())

	_, err := s.ListGitHubInstallations(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ListGitHubInstallationsRequest{ProjectId: testProject})))

	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}

func TestServer_GitHubApp_MapsServiceErrors(t *testing.T) {
	cases := map[error]connect.Code{
		application.ErrGitHubStateInvalid:            connect.CodeInvalidArgument,
		application.ErrGitHubInstallationForbidden:   connect.CodePermissionDenied,
		application.ErrGitHubInstallationTaken:       connect.CodeAlreadyExists,
		application.ErrGitHubInstallationNotFound:    connect.CodeNotFound,
		application.ErrGitHubInstallationInUse:       connect.CodeFailedPrecondition,
		application.ErrGitHubInstallationUnavailable: connect.CodeFailedPrecondition,
		application.ErrGitHubTemporarilyUnavailable:  connect.CodeUnavailable,
	}
	for cause, want := range cases {
		t.Run(cause.Error(), func(t *testing.T) {
			s := newGitHubAppServer(&fakeGitHubAppOps{err: cause}, authztest.NewAllowAllPermissionChecker())

			_, err := s.CompleteGitHubInstallation(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CompleteGitHubInstallationRequest{ProjectId: testProject})))

			require.Equal(t, want, connect.CodeOf(err))
		})
	}
}

func TestServer_GitHubApp_EveryRPCNeedsItsPermission(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		call func(s *application.Server) error
		want string
	}{
		"list installations": {func(s *application.Server) error {
			_, err := s.ListGitHubInstallations(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListGitHubInstallationsRequest{ProjectId: testProject})))
			return err
		}, application.PermissionGitCredentialsRead},
		"list repositories": {func(s *application.Server) error {
			_, err := s.ListGitHubRepositories(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.ListGitHubRepositoriesRequest{ProjectId: testProject, GithubInstallationId: 7})))
			return err
		}, application.PermissionGitCredentialsRead},
		"delete installation": {func(s *application.Server) error {
			_, err := s.DeleteGitHubInstallation(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.DeleteGitHubInstallationRequest{ProjectId: testProject, GithubInstallationId: 7})))
			return err
		}, application.PermissionGitCredentialsDelete},
		"install url": {func(s *application.Server) error {
			_, err := s.GetGitHubInstallUrl(connecttest.WithRequest(t, ctx, withCaller(&applicationv1.GetGitHubInstallUrlRequest{ProjectId: testProject})))
			return err
		}, application.PermissionGitCredentialsCreate},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			authz := authztest.NewAllowAllPermissionChecker()
			s := newGitHubAppServer(&fakeGitHubAppOps{installation: linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive)}, authz)

			require.NoError(t, tc.call(s))

			require.Equal(t, tc.want, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
		})
	}
}

func TestServer_CompleteGitHubInstallation_RecordsTheUnlinkOnTheProjectItWasMovedFrom(t *testing.T) {
	rec := &captureRecorder{}
	ops := &fakeGitHubAppOps{movedFrom: "proj-old", installation: linkedInstallation(testProject, 7, paasv1beta1.GitHubInstallationActive)}
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewAllowAllPermissionChecker(),
		application.WithGitHubApp(ops), application.WithAuditRecorder(rec))

	_, err := s.CompleteGitHubInstallation(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CompleteGitHubInstallationRequest{ProjectId: testProject})))

	require.NoError(t, err)
	require.Len(t, rec.events, 2)
	require.Equal(t, "proj-old", rec.events[0].ProjectID)
	require.Equal(t, "application.githubinstallations.unlink", rec.events[0].Action)
	require.Equal(t, testProject, rec.events[1].ProjectID)
	require.Equal(t, "application.githubinstallations.link", rec.events[1].Action)
}
