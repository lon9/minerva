package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/services/application"
)

// fakeGitCredentialOps records the calls the Connect handler forwards.
type fakeGitCredentialOps struct {
	gc   *paasv1beta1.GitCredential
	list []paasv1beta1.GitCredential
	next string
	err  error

	calls     int
	gotCreate application.GitCredentialCreateInput
	gotID     string
	gotSize   int
	gotToken  string
}

func (f *fakeGitCredentialOps) CreateGitCredential(_ context.Context, in application.GitCredentialCreateInput) (*paasv1beta1.GitCredential, error) {
	f.calls++
	f.gotCreate = in
	return f.gc, f.err
}

func (f *fakeGitCredentialOps) GetGitCredential(_ context.Context, _, _, id string) (*paasv1beta1.GitCredential, error) {
	f.calls++
	f.gotID = id
	return f.gc, f.err
}

func (f *fakeGitCredentialOps) ListGitCredentials(_ context.Context, _, _ string, size int, token string) ([]paasv1beta1.GitCredential, string, error) {
	f.calls++
	f.gotSize, f.gotToken = size, token
	return f.list, f.next, f.err
}

func (f *fakeGitCredentialOps) DeleteGitCredential(_ context.Context, _, _, id string) error {
	f.calls++
	f.gotID = id
	return f.err
}

func newGitCredentialServer(ops *fakeGitCredentialOps, authz *authztest.FakePermissionChecker, opts ...application.ServerOption) *application.Server {
	return application.NewServer(&fakeApplicationOps{}, authz, append([]application.ServerOption{application.WithGitCredentials(ops)}, opts...)...)
}

func TestServer_CreateGitCredential_TranslatesRequestAndNeverEchoesSecretValues(t *testing.T) {
	// Arrange
	ops := &fakeGitCredentialOps{gc: existingGitCredential(testGitCredentialID)}
	authz := authztest.NewAllowAllPermissionChecker()
	s := newGitCredentialServer(ops, authz)

	// Act
	resp, err := s.CreateGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateGitCredentialRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "pat",
		Type: applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN, Host: "github.com",
		Secret: &applicationv1.GitCredentialSecret{Username: "x-access-token", Token: "ghp_secret"},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "application.gitcredentials.create", authz.GotPermissionKey)
	require.Equal(t, testProject, authz.GotProjectID)
	in := ops.gotCreate
	require.Equal(t, paasv1beta1.GitCredentialHTTPSToken, in.Type)
	require.Equal(t, "github.com", in.Host)
	require.Equal(t, application.GitCredentialSecret{Username: "x-access-token", Token: "ghp_secret"}, in.Secret)
	require.Equal(t, testGitCredentialID, resp.GetGitCredentialId())
	require.Equal(t, applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN, resp.GetType())
	require.Equal(t, testProject, resp.GetProjectId())
	require.NotContains(t, resp.String(), "ghp_secret")
}

func TestServer_CreateGitCredential_MapsSSHKeyType(t *testing.T) {
	// Arrange
	ops := &fakeGitCredentialOps{gc: existingGitCredential(testGitCredentialID)}
	s := newGitCredentialServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateGitCredentialRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "k", Type: applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_SSH_KEY, Host: "git.example.com",
		Secret: &applicationv1.GitCredentialSecret{SshPrivateKey: "pem", KnownHosts: "kh"},
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, paasv1beta1.GitCredentialSSHKey, ops.gotCreate.Type)
	require.Equal(t, application.GitCredentialSecret{SSHPrivateKey: "pem", KnownHosts: "kh"}, ops.gotCreate.Secret)
}

func TestServer_CreateGitCredential_UnspecifiedTypeIsInvalidArgument(t *testing.T) {
	// Arrange
	ops := &fakeGitCredentialOps{gc: existingGitCredential(testGitCredentialID), err: application.ErrInvalidArgument}
	s := newGitCredentialServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateGitCredentialRequest{ProjectId: testProject, EnvironmentId: testEnvID})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestServer_GitCredentialRPCs_NeedTheirPermission(t *testing.T) {
	// Arrange
	ops := &fakeGitCredentialOps{gc: existingGitCredential(testGitCredentialID), list: []paasv1beta1.GitCredential{*existingGitCredential(testGitCredentialID)}, next: "tok"}
	cases := map[string]struct {
		call func(*application.Server) error
		key  string
	}{
		"get": {func(s *application.Server) error {
			_, err := s.GetGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetGitCredentialRequest{ProjectId: testProject, EnvironmentId: testEnvID, GitCredentialId: testGitCredentialID})))
			return err
		}, "application.gitcredentials.read"},
		"list": {func(s *application.Server) error {
			resp, err := s.ListGitCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ListGitCredentialsRequest{ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 5, PageToken: "t"})))
			if err == nil {
				require.Len(t, resp.GetGitCredentials(), 1)
				require.Equal(t, "tok", resp.GetNextPageToken())
			}
			return err
		}, "application.gitcredentials.read"},
		"delete": {func(s *application.Server) error {
			_, err := s.DeleteGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.DeleteGitCredentialRequest{ProjectId: testProject, EnvironmentId: testEnvID, GitCredentialId: testGitCredentialID})))
			return err
		}, "application.gitcredentials.delete"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			allow := authztest.NewAllowAllPermissionChecker()
			err := tc.call(newGitCredentialServer(ops, allow))
			denied := tc.call(newGitCredentialServer(&fakeGitCredentialOps{}, authztest.NewDenyAllPermissionChecker()))

			// Assert
			require.NoError(t, err)
			require.Equal(t, tc.key, allow.GotPermissionKey)
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(denied))
		})
	}
}

func TestServer_GitCredentialRPCs_AreUnimplementedWithoutOps(t *testing.T) {
	// Arrange
	s := application.NewServer(&fakeApplicationOps{}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.ListGitCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.ListGitCredentialsRequest{ProjectId: testProject, EnvironmentId: testEnvID})))

	// Assert
	require.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

func TestServer_GitCredentialErrors_MapToConnectCodes(t *testing.T) {
	cases := map[string]struct {
		err  error
		want connect.Code
	}{
		"not found":    {application.ErrGitCredentialNotFound, connect.CodeNotFound},
		"env missing":  {envensure.ErrEnvironmentNotFound, connect.CodeNotFound},
		"in use":       {application.ErrGitCredentialInUse, connect.CodeFailedPrecondition},
		"too many":     {application.ErrTooManyGitCredentials, connect.CodeResourceExhausted},
		"unexpected":   {errors.New("boom"), connect.CodeInternal},
		"not ready":    {&envensure.NamespaceNotReadyError{}, connect.CodeUnavailable},
		"bad argument": {application.ErrInvalidArgument, connect.CodeInvalidArgument},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := newGitCredentialServer(&fakeGitCredentialOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.GetGitCredentialRequest{ProjectId: testProject, EnvironmentId: testEnvID, GitCredentialId: testGitCredentialID})))

			// Assert
			require.Equal(t, tc.want, connect.CodeOf(err))
		})
	}
}

func TestServer_GitCredentialCreateAndDelete_AreAuditedWithoutSecretValues(t *testing.T) {
	// Arrange
	ops := &fakeGitCredentialOps{gc: existingGitCredential(testGitCredentialID)}
	rec := &captureRecorder{}
	s := newGitCredentialServer(ops, authztest.NewAllowAllPermissionChecker(), application.WithAuditRecorder(rec))

	// Act
	_, createErr := s.CreateGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.CreateGitCredentialRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "pat", Type: applicationv1.GitCredentialType_GIT_CREDENTIAL_TYPE_HTTPS_TOKEN, Host: "github.com",
		Secret: &applicationv1.GitCredentialSecret{Username: "u", Token: "ghp_secret"},
	})))
	_, deleteErr := s.DeleteGitCredential(connecttest.WithRequest(t, context.Background(), withCaller(&applicationv1.DeleteGitCredentialRequest{ProjectId: testProject, EnvironmentId: testEnvID, GitCredentialId: testGitCredentialID})))

	// Assert
	require.NoError(t, createErr)
	require.NoError(t, deleteErr)
	require.Len(t, rec.events, 2)
	require.Equal(t, "application.gitcredentials.create", rec.events[0].Action)
	require.Equal(t, "application.gitcredentials.delete", rec.events[1].Action)
	for _, e := range rec.events {
		require.Equal(t, "gitcredential", e.ResourceType)
		require.Equal(t, testGitCredentialID, e.ResourceID)
		require.Equal(t, testProject, e.ProjectID)
		require.NotContains(t, e.Metadata, "ghp_secret")
	}
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(rec.events[0].Metadata), &meta))
	require.Equal(t, testEnvID, meta["environment_id"])
	require.Equal(t, "github.com", meta["host"])
}
