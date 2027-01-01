package application_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

func githubAppGitCredential() *paasv1beta1.GitCredential {
	return &paasv1beta1.GitCredential{
		Name: testGitCredentialID, Namespace: testNS,
		Spec: paasv1beta1.GitCredentialSpec{
			DisplayName: "acme/web", Type: paasv1beta1.GitCredentialGitHubApp, Host: "github.com",
			GitHub: &paasv1beta1.GitCredentialGitHub{InstallationID: 7, RepositoryID: 99, RepositoryFullName: "acme/web"},
		},
	}
}

func TestService_UpdateApplication_FillsAutoBuildURLFromAGitHubAppCredential(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"), githubAppGitCredential())
	s := newService(c, newDirectory())

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{AutoBuild: &applicationv1.AutoBuildSettings{Enabled: true, Branch: "main", CredentialRef: testGitCredentialID}}, "auto_build"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://github.com/acme/web.git", updated.Spec.AutoBuild.URL)
}

func TestService_UpdateApplication_KeepsAGivenAutoBuildURL(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"), githubAppGitCredential())
	s := newService(c, newDirectory())

	// Act
	updated, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{AutoBuild: &applicationv1.AutoBuildSettings{Enabled: true, Url: "https://github.com/acme/web.git", Branch: "main", CredentialRef: testGitCredentialID}}, "auto_build"))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://github.com/acme/web.git", updated.Spec.AutoBuild.URL)
}

func TestService_UpdateApplication_RejectsAnEmptyAutoBuildURLWithoutACredential(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingApplication("app-aaaaaaaaaa", "web"))
	s := newService(c, newDirectory())

	// Act
	_, err := updateApplication(t, s, context.Background(), updateInput("app-aaaaaaaaaa", &applicationv1.Application{AutoBuild: &applicationv1.AutoBuildSettings{Enabled: true, Branch: "main"}}, "auto_build"))

	// Assert
	require.ErrorIs(t, err, application.ErrInvalidArgument)
}
