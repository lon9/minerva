package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newGitCredential(mutate func(*paasv1beta1.GitCredentialSpec)) *paasv1beta1.GitCredential {
	gc := &paasv1beta1.GitCredential{
		Name: "gcr-abcdefghij", Namespace: "default",
		Spec: paasv1beta1.GitCredentialSpec{
			DisplayName: "github token", Type: paasv1beta1.GitCredentialHTTPSToken, Host: "github.com", SecretRef: "gcr-abcdefghij-secret",
		},
	}
	if mutate != nil {
		mutate(&gc.Spec)
	}
	return gc
}

func TestGitCredentialCRD_acceptsBothTypes(t *testing.T) {
	c := startCRDEnvtest(t)
	ssh := newGitCredential(func(s *paasv1beta1.GitCredentialSpec) { s.Type = paasv1beta1.GitCredentialSSHKey })
	ssh.Name = "gcr-sshsshsshs"

	require.NoError(t, c.Create(context.Background(), newGitCredential(nil)))
	require.NoError(t, c.Create(context.Background(), ssh))
}

func TestGitCredentialCRD_rejectsInvalidSpecs(t *testing.T) {
	cases := map[string]func(*paasv1beta1.GitCredentialSpec){
		"unknown type":      func(s *paasv1beta1.GitCredentialSpec) { s.Type = "oauth" },
		"empty host":        func(s *paasv1beta1.GitCredentialSpec) { s.Host = "" },
		"uppercase host":    func(s *paasv1beta1.GitCredentialSpec) { s.Host = "GitHub.com" },
		"host with a path":  func(s *paasv1beta1.GitCredentialSpec) { s.Host = "github.com/org" },
		"host with a port":  func(s *paasv1beta1.GitCredentialSpec) { s.Host = "github.com:443" },
		"host with a user":  func(s *paasv1beta1.GitCredentialSpec) { s.Host = "me@github.com" },
		"empty secret ref":  func(s *paasv1beta1.GitCredentialSpec) { s.SecretRef = "" },
		"empty displayName": func(s *paasv1beta1.GitCredentialSpec) { s.DisplayName = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newGitCredential(mutate)))
		})
	}
}

func newGitHubAppCredential(mutate func(*paasv1beta1.GitCredentialSpec)) *paasv1beta1.GitCredential {
	gc := &paasv1beta1.GitCredential{
		Name: "gcr-githubapp1", Namespace: "default",
		Spec: paasv1beta1.GitCredentialSpec{
			DisplayName: "acme/web", Type: paasv1beta1.GitCredentialGitHubApp, Host: "github.com",
			GitHub: &paasv1beta1.GitCredentialGitHub{InstallationID: 7, RepositoryID: 99, RepositoryFullName: "acme/web"},
		},
	}
	if mutate != nil {
		mutate(&gc.Spec)
	}
	return gc
}

func TestGitCredentialCRD_acceptsGitHubAppWithoutSecret(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newGitHubAppCredential(nil)))
}

func TestGitCredentialCRD_rejectsInconsistentGitHubAppSpecs(t *testing.T) {
	cases := map[string]*paasv1beta1.GitCredential{
		"github-app without github": newGitHubAppCredential(func(s *paasv1beta1.GitCredentialSpec) { s.GitHub = nil }),
		"github-app with a secret":  newGitHubAppCredential(func(s *paasv1beta1.GitCredentialSpec) { s.SecretRef = "x" }),
		"github-app on another host": newGitHubAppCredential(func(s *paasv1beta1.GitCredentialSpec) {
			s.Host = "gitlab.example.com"
		}),
		"github-app with a zero repository": newGitHubAppCredential(func(s *paasv1beta1.GitCredentialSpec) { s.GitHub.RepositoryID = 0 }),
		"token with github": newGitCredential(func(s *paasv1beta1.GitCredentialSpec) {
			s.GitHub = &paasv1beta1.GitCredentialGitHub{InstallationID: 1, RepositoryID: 1}
		}),
	}
	for name, gc := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), gc))
		})
	}
}
