package application_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type fakeGitHubAppServer struct {
	applicationv1.UnimplementedGitHubAppServiceServer

	completed *applicationv1.CompleteGitHubInstallationRequest
	deleted   *applicationv1.DeleteGitHubInstallationRequest
	repoQuery *applicationv1.ListGitHubRepositoriesRequest
}

func (f *fakeGitHubAppServer) GetGitHubInstallUrl(_ context.Context, r *applicationv1.GetGitHubInstallUrlRequest) (*applicationv1.GetGitHubInstallUrlResponse, error) {
	return &applicationv1.GetGitHubInstallUrlResponse{InstallUrl: "https://github.com/apps/minerva/installations/new?state=" + r.ProjectId}, nil
}

func (f *fakeGitHubAppServer) CompleteGitHubInstallation(_ context.Context, r *applicationv1.CompleteGitHubInstallationRequest) (*applicationv1.GitHubInstallation, error) {
	f.completed = r
	return &applicationv1.GitHubInstallation{GithubInstallationId: r.GithubInstallationId, AccountLogin: "acme"}, nil
}

func (f *fakeGitHubAppServer) ListGitHubInstallations(context.Context, *applicationv1.ListGitHubInstallationsRequest) (*applicationv1.ListGitHubInstallationsResponse, error) {
	return &applicationv1.ListGitHubInstallationsResponse{Installations: []*applicationv1.GitHubInstallation{{
		GithubInstallationId: 7, AccountLogin: "acme", AccountType: "Organization", RepositorySelection: "selected",
		State: applicationv1.GitHubInstallationState_GIT_HUB_INSTALLATION_STATE_SUSPENDED,
	}}}, nil
}

func (f *fakeGitHubAppServer) DeleteGitHubInstallation(_ context.Context, r *applicationv1.DeleteGitHubInstallationRequest) (*applicationv1.DeleteGitHubInstallationResponse, error) {
	f.deleted = r
	return &applicationv1.DeleteGitHubInstallationResponse{}, nil
}

func (f *fakeGitHubAppServer) ListGitHubRepositories(_ context.Context, r *applicationv1.ListGitHubRepositoriesRequest) (*applicationv1.ListGitHubRepositoriesResponse, error) {
	f.repoQuery = r
	return &applicationv1.ListGitHubRepositoriesResponse{Repositories: []*applicationv1.GitHubRepository{{RepositoryId: 99, FullName: "acme/web", Private: true}}}, nil
}

func newGitHubAppFactory(t *testing.T, fake *fakeGitHubAppServer) (*cmdutil.Factory, *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(s *grpc.Server) { applicationv1.RegisterGitHubAppServiceServer(s, fake) })
}

func runGitHubApp(t *testing.T, f *cmdutil.Factory, out *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, clitest.NewRootCmd(application.NewGitHubAppCommand(f)), out, append([]string{"github-app"}, args...)...)
}

func TestGitHubAppInstallURL_PrintsTheURL(t *testing.T) {
	f, out := newGitHubAppFactory(t, &fakeGitHubAppServer{})

	err := runGitHubApp(t, f, out, "install-url", "--project", "p-1")

	if err != nil || !strings.Contains(out.String(), "https://github.com/apps/minerva/installations/new?state=p-1") {
		t.Errorf("err = %v, output = %q", err, out.String())
	}
}

func TestGitHubAppComplete_ReadsTheParametersFromTheRedirectURL(t *testing.T) {
	fake := &fakeGitHubAppServer{}
	f, out := newGitHubAppFactory(t, fake)

	err := runGitHubApp(t, f, out, "complete", "--project", "p-1",
		"--callback-url", "https://console.example.com/github-app/callback?code=abc&installation_id=7&setup_action=install&state=s.t")

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	got := fake.completed
	if got == nil || got.ProjectId != "p-1" || got.GithubInstallationId != 7 || got.Code != "abc" || got.State != "s.t" {
		t.Errorf("CompleteGitHubInstallation got %+v", got)
	}
	if !strings.Contains(out.String(), "acme") || strings.Contains(out.String(), "abc") {
		t.Errorf("output = %q, want the account and never the code", out.String())
	}
}

func TestGitHubAppComplete_RejectsAnIncompleteRedirectURLWithoutCallingTheServer(t *testing.T) {
	for name, callback := range map[string]string{
		"no installation id":  "https://c.example/cb?code=a&state=s",
		"bad installation id": "https://c.example/cb?installation_id=x&code=a&state=s",
		"no code":             "https://c.example/cb?installation_id=7&state=s",
		"no state":            "https://c.example/cb?installation_id=7&code=a",
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeGitHubAppServer{}
			f, out := newGitHubAppFactory(t, fake)

			err := runGitHubApp(t, f, out, "complete", "--project", "p-1", "--callback-url", callback)

			if err == nil || fake.completed != nil {
				t.Errorf("err = %v, completed = %+v, want a client-side error and no call", err, fake.completed)
			}
		})
	}
}

func TestGitHubAppInstallationsAndRepositories_PrintColumns(t *testing.T) {
	fake := &fakeGitHubAppServer{}
	f, out := newGitHubAppFactory(t, fake)

	if err := runGitHubApp(t, f, out, "installations", "list", "--project", "p-1"); err != nil {
		t.Fatalf("installations list: %v", err)
	}
	for _, want := range []string{"7", "acme", "Organization", "selected", "suspended"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("installations output = %q, want %q", out.String(), want)
		}
	}

	out.Reset()
	if err := runGitHubApp(t, f, out, "repositories", "list", "--project", "p-1", "--installation-id", "7"); err != nil {
		t.Fatalf("repositories list: %v", err)
	}
	if !strings.Contains(out.String(), "acme/web") || !strings.Contains(out.String(), "99") || fake.repoQuery.GithubInstallationId != 7 {
		t.Errorf("repositories output = %q, query = %+v", out.String(), fake.repoQuery)
	}
}

func TestGitHubAppInstallationsDelete_NeedsConfirmationOrYes(t *testing.T) {
	fake := &fakeGitHubAppServer{}
	f, out := newGitHubAppFactory(t, fake)

	if err := runGitHubApp(t, f, out, "installations", "delete", "7", "--project", "p-1", "--yes"); err != nil {
		t.Fatalf("exec: %v", err)
	}
	if fake.deleted == nil || fake.deleted.GithubInstallationId != 7 || fake.deleted.ProjectId != "p-1" {
		t.Errorf("DeleteGitHubInstallation got %+v", fake.deleted)
	}

	fake.deleted = nil
	if err := runGitHubApp(t, f, out, "installations", "delete", "not-a-number", "--project", "p-1", "--yes"); err == nil || fake.deleted != nil {
		t.Errorf("err = %v, deleted = %+v, want a client-side error", err, fake.deleted)
	}
}

func TestGitCredentialsCreate_GitHubAppSendsTheRepositoryAndNoSecret(t *testing.T) {
	fake := &fakeGitCredentialServer{}
	f, out := newGitCredentialFactory(t, fake)
	args := append([]string{"git-credentials", "create"}, scopeArgs()...)
	args = append(args, "--name", "acme/web", "--type", "github-app", "--github-installation", "7", "--github-repository", "99")

	err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, args...)

	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	got := fake.created
	if got.Type != applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_GITHUB_APP || got.GithubRepository.GetGithubInstallationId() != 7 || got.GithubRepository.GetRepositoryId() != 99 {
		t.Errorf("created = %+v", got)
	}
	if got.Secret != nil || got.Host != "" {
		t.Errorf("a github-app credential carries no secret and no host: %+v", got)
	}
}

func TestGitCredentialsCreate_GitHubAppRejectsBadFlagCombinations(t *testing.T) {
	token := writeTemp(t, "token", "t")
	cases := map[string][]string{
		"missing installation":  {"--name", "n", "--type", "github-app", "--github-repository", "99"},
		"missing repository":    {"--name", "n", "--type", "github-app", "--github-installation", "7"},
		"with a token file":     {"--name", "n", "--type", "github-app", "--github-installation", "7", "--github-repository", "99", "--token-file", token},
		"on another host":       {"--name", "n", "--type", "github-app", "--github-installation", "7", "--github-repository", "99", "--host", "gitlab.com"},
		"github flags on https": {"--name", "n", "--host", "github.com", "--token-file", token, "--github-installation", "7"},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			fake := &fakeGitCredentialServer{}
			f, out := newGitCredentialFactory(t, fake)
			args := append(append([]string{"git-credentials", "create"}, scopeArgs()...), extra...)

			err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, args...)

			if err == nil || fake.created != nil {
				t.Errorf("err = %v, created = %+v, want a client-side error and no call", err, fake.created)
			}
		})
	}
}
