package application_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

type fakeGitCredentialServer struct {
	applicationv1.UnimplementedGitCredentialServiceServer
	gc  *applicationv1.GitCredential
	all []*applicationv1.GitCredential

	created *applicationv1.CreateGitCredentialRequest
	deleted *applicationv1.DeleteGitCredentialRequest
}

func (f *fakeGitCredentialServer) CreateGitCredential(_ context.Context, r *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error) {
	f.created = r
	return &applicationv1.GitCredential{GitCredentialId: "gcr-1", DisplayName: r.DisplayName, Type: r.Type, Host: r.Host}, nil
}

func (f *fakeGitCredentialServer) GetGitCredential(context.Context, *applicationv1.GetGitCredentialRequest) (*applicationv1.GitCredential, error) {
	return f.gc, nil
}

func (f *fakeGitCredentialServer) ListGitCredentials(context.Context, *applicationv1.ListGitCredentialsRequest) (*applicationv1.ListGitCredentialsResponse, error) {
	return &applicationv1.ListGitCredentialsResponse{GitCredentials: f.all}, nil
}

func (f *fakeGitCredentialServer) DeleteGitCredential(_ context.Context, r *applicationv1.DeleteGitCredentialRequest) (*applicationv1.DeleteGitCredentialResponse, error) {
	f.deleted = r
	return &applicationv1.DeleteGitCredentialResponse{}, nil
}

func newGitCredentialFactory(t *testing.T, fake *fakeGitCredentialServer) (*cmdutil.Factory, *bytes.Buffer) {
	t.Helper()
	f, stdout := clitest.NewFactory(t, func(s *grpc.Server) {
		applicationv1.RegisterGitCredentialServiceServer(s, fake)
	})
	return f, stdout
}

func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	return path
}

func TestGitCredentialsCreate_HTTPSTokenReadsTheTokenFromAFileAndNeverEchoesIt(t *testing.T) {
	// Arrange
	fake := &fakeGitCredentialServer{}
	f, out := newGitCredentialFactory(t, fake)
	tokenFile := writeTemp(t, "token", "ghp_secret\n")
	args := append([]string{"git-credentials", "create"}, scopeArgs()...)
	args = append(args, "--name", "github pat", "--host", "github.com", "--token-file", tokenFile)

	// Act
	err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, args...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v\noutput:\n%s", err, out.String())
	}
	got := fake.created
	if got == nil || got.ProjectId != "p-1" || got.EnvironmentId != "env-1" || got.Host != "github.com" || got.DisplayName != "github pat" {
		t.Fatalf("CreateGitCredential got %+v", got)
	}
	if got.Type != applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN {
		t.Errorf("type = %v, want https token by default", got.Type)
	}
	if got.Secret.GetToken() != "ghp_secret" || got.Secret.GetUsername() != "x-access-token" {
		t.Errorf("secret = %+v, want the trimmed token and the default username", got.Secret)
	}
	if !strings.Contains(out.String(), "gcr-1") || strings.Contains(out.String(), "ghp_secret") {
		t.Errorf("output = %q, want the id and no token", out.String())
	}
}

func TestGitCredentialsCreate_TokenFromStdin(t *testing.T) {
	// Arrange
	fake := &fakeGitCredentialServer{}
	f, out := newGitCredentialFactory(t, fake)
	f.IOStreams.In = strings.NewReader("from-stdin\n")
	args := append([]string{"git-credentials", "create"}, scopeArgs()...)
	args = append(args, "--name", "n", "--host", "github.com", "--username", "bot", "--token-file", "-")

	// Act
	err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, args...)

	// Assert
	if err != nil || fake.created.Secret.GetToken() != "from-stdin" || fake.created.Secret.GetUsername() != "bot" {
		t.Errorf("err = %v, created = %+v", err, fake.created)
	}
}

func TestGitCredentialsCreate_SSHKeySendsKeyAndKnownHosts(t *testing.T) {
	// Arrange
	fake := &fakeGitCredentialServer{}
	f, out := newGitCredentialFactory(t, fake)
	key := writeTemp(t, "id", "-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----\n")
	hosts := writeTemp(t, "known_hosts", "git.example.com ssh-ed25519 AAAA\n")
	args := append([]string{"git-credentials", "create"}, scopeArgs()...)
	args = append(args, "--name", "deploy key", "--type", "ssh-key", "--host", "git.example.com", "--ssh-key-file", key, "--known-hosts-file", hosts)

	// Act
	err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, args...)

	// Assert
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	s := fake.created.Secret
	if fake.created.Type != applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY || !strings.Contains(s.GetSshPrivateKey(), "PRIVATE KEY") || s.GetKnownHosts() != "git.example.com ssh-ed25519 AAAA\n" {
		t.Errorf("created = %+v", fake.created)
	}
	if s.GetToken() != "" || s.GetUsername() != "" {
		t.Errorf("an ssh-key credential must not carry a token or username: %+v", s)
	}
}

func TestGitCredentialsCreate_RejectsBadFlagCombinationsBeforeCallingTheServer(t *testing.T) {
	token := writeTemp(t, "token", "t")
	key := writeTemp(t, "id", "k")
	cases := map[string][]string{
		"https without token file": {"--name", "n", "--host", "h.com"},
		"unknown type":             {"--name", "n", "--host", "h.com", "--type", "password", "--token-file", token},
		"ssh without key file":     {"--name", "n", "--host", "h.com", "--type", "ssh-key", "--known-hosts-file", token},
		"ssh without known hosts":  {"--name", "n", "--host", "h.com", "--type", "ssh-key", "--ssh-key-file", key},
		"token file on ssh":        {"--name", "n", "--host", "h.com", "--type", "ssh-key", "--ssh-key-file", key, "--known-hosts-file", token, "--token-file", token},
		"ssh key file on https":    {"--name", "n", "--host", "h.com", "--token-file", token, "--ssh-key-file", key},
		"missing token file":       {"--name", "n", "--host", "h.com", "--token-file", filepath.Join(t.TempDir(), "nope")},
		"no name":                  {"--host", "h.com", "--token-file", token},
		"no host":                  {"--name", "n", "--token-file", token},
		"empty token file":         {"--name", "n", "--host", "h.com", "--token-file", writeTemp(t, "empty", "\n")},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			fake := &fakeGitCredentialServer{}
			f, out := newGitCredentialFactory(t, fake)
			args := append(append([]string{"git-credentials", "create"}, scopeArgs()...), extra...)

			// Act
			err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, args...)

			// Assert
			if err == nil || fake.created != nil {
				t.Errorf("err = %v, created = %+v, want a client-side error and no call", err, fake.created)
			}
		})
	}
}

func TestGitCredentialsGetAndList_PrintMetadataColumns(t *testing.T) {
	// Arrange
	gc := &applicationv1.GitCredential{
		GitCredentialId: "gcr-1", DisplayName: "github pat", Host: "github.com",
		Type: applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN, CreateTime: timestamppb.New(time.Unix(1_700_000_000, 0)),
	}
	ssh := &applicationv1.GitCredential{GitCredentialId: "gcr-2", DisplayName: "key", Host: "git.example.com", Type: applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY}
	fake := &fakeGitCredentialServer{gc: gc, all: []*applicationv1.GitCredential{gc, ssh}}
	f, out := newGitCredentialFactory(t, fake)
	root := clitest.NewRootCmd(application.NewGitCredentialsCommand(f))

	// Act
	getErr := clitest.Exec(t, root, out, append([]string{"git-credentials", "get", "gcr-1"}, scopeArgs()...)...)
	getOut := out.String()
	listErr := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, append([]string{"git-credentials", "list"}, scopeArgs()...)...)

	// Assert
	if getErr != nil || listErr != nil {
		t.Fatalf("get err = %v, list err = %v", getErr, listErr)
	}
	for _, want := range []string{"gcr-1", "github pat", "github.com", "https-token"} {
		if !strings.Contains(getOut, want) {
			t.Errorf("get output = %q, want %q", getOut, want)
		}
	}
	for _, want := range []string{"gcr-2", "git.example.com", "ssh-key"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("list output = %q, want %q", out.String(), want)
		}
	}
}

func TestGitCredentialsDelete_WithYesDeletes(t *testing.T) {
	// Arrange
	fake := &fakeGitCredentialServer{}
	f, out := newGitCredentialFactory(t, fake)

	// Act
	err := clitest.Exec(t, clitest.NewRootCmd(application.NewGitCredentialsCommand(f)), out, append([]string{"git-credentials", "delete", "gcr-1", "--yes"}, scopeArgs()...)...)

	// Assert
	if err != nil || fake.deleted == nil || fake.deleted.GitCredentialId != "gcr-1" || fake.deleted.ProjectId != "p-1" {
		t.Errorf("err = %v, deleted = %+v", err, fake.deleted)
	}
}
