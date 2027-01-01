package v1beta1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func newGitHubInstallation(mutate func(*paasv1beta1.GitHubInstallationSpec)) *paasv1beta1.GitHubInstallation {
	gi := &paasv1beta1.GitHubInstallation{
		Name: paasv1beta1.GitHubInstallationName(7), Namespace: "default",
		Spec: paasv1beta1.GitHubInstallationSpec{
			InstallationID: 7, ProjectID: "prj-1", AccountLogin: "acme", AccountType: "Organization",
			RepositorySelection: "selected", CreatedBy: "user-1",
		},
		Status: paasv1beta1.GitHubInstallationStatus{State: paasv1beta1.GitHubInstallationActive},
	}
	if mutate != nil {
		mutate(&gi.Spec)
	}
	return gi
}

func TestGitHubInstallationName(t *testing.T) {
	require.Equal(t, "ghi-7", paasv1beta1.GitHubInstallationName(7))
}

func TestGitHubInstallationCRD_acceptsValidSpecAndRejectsASecondLinkOfTheSameInstallation(t *testing.T) {
	c := startCRDEnvtest(t)

	require.NoError(t, c.Create(context.Background(), newGitHubInstallation(nil)))
	other := newGitHubInstallation(func(s *paasv1beta1.GitHubInstallationSpec) { s.ProjectID = "prj-2" })

	require.Error(t, c.Create(context.Background(), other))
}

func TestGitHubInstallationCRD_rejectsInvalidSpecs(t *testing.T) {
	cases := map[string]func(*paasv1beta1.GitHubInstallationSpec){
		"zero installation id": func(s *paasv1beta1.GitHubInstallationSpec) { s.InstallationID = 0 },
		"empty project":        func(s *paasv1beta1.GitHubInstallationSpec) { s.ProjectID = "" },
		"unknown account type": func(s *paasv1beta1.GitHubInstallationSpec) { s.AccountType = "Bot" },
		"unknown selection":    func(s *paasv1beta1.GitHubInstallationSpec) { s.RepositorySelection = "some" },
		"empty creator":        func(s *paasv1beta1.GitHubInstallationSpec) { s.CreatedBy = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := startCRDEnvtest(t)

			require.Error(t, c.Create(context.Background(), newGitHubInstallation(mutate)))
		})
	}
}
