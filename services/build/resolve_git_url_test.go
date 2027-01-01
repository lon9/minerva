package build_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/services/build"
)

func TestResolveGitURL_KeepsAGivenURL(t *testing.T) {
	// Arrange
	c := newClient(t, githubAppCredentialObject())

	// Act
	got, err := build.ResolveGitURL(context.Background(), c, testEnvID, testCredentialID, "https://github.com/acme/other.git")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://github.com/acme/other.git", got)
}

func TestResolveGitURL_FillsTheRepositoryOfAGitHubAppCredentialWhenURLIsEmpty(t *testing.T) {
	// Arrange
	c := newClient(t, githubAppCredentialObject())

	// Act
	got, err := build.ResolveGitURL(context.Background(), c, testEnvID, testCredentialID, "")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://github.com/acme/web.git", got)
}

func TestResolveGitURL_LeavesAnEmptyURLEmptyWithoutACredential(t *testing.T) {
	// Arrange
	c := newClient(t)

	// Act
	got, err := build.ResolveGitURL(context.Background(), c, testEnvID, "", "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, got, "the caller's own validation reports the missing url")
}

func TestResolveGitURL_RefusesAnEmptyURLForANonGitHubAppCredential(t *testing.T) {
	// Arrange
	c := newClient(t, gitCredential(testCredentialID, "github.com"))

	// Act
	_, err := build.ResolveGitURL(context.Background(), c, testEnvID, testCredentialID, "")

	// Assert
	require.ErrorIs(t, err, build.ErrInvalidArgument)
	require.Contains(t, err.Error(), "GitHub App")
}

func TestResolveGitURL_ReportsAMissingCredential(t *testing.T) {
	// Arrange
	c := newClient(t)

	// Act
	_, err := build.ResolveGitURL(context.Background(), c, testEnvID, testCredentialID, "")

	// Assert
	require.ErrorIs(t, err, build.ErrGitCredentialNotFound)
}

func TestService_TriggerBuild_FillsTheURLFromAGitHubAppCredential(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true), githubAppCredentialObject())
	in := triggerInput()
	in.Source.Git.URL = ""
	in.Source.Git.CredentialRef = testCredentialID

	// Act
	got, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, "https://github.com/acme/web.git", got.Spec.Source.Git.URL)
	require.Empty(t, in.Source.Git.URL, "the caller's input is not mutated")
}

func TestService_TriggerBuild_StillRequiresTheURLWithoutACredential(t *testing.T) {
	// Arrange
	c := newClient(t, environment(testProject, true))
	in := triggerInput()
	in.Source.Git.URL = ""

	// Act
	_, err := build.NewService(c).TriggerBuild(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, build.ErrInvalidArgument)
}
