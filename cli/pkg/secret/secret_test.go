package secret_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/secret"
	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
)

const (
	project  = "11111111-1111-4111-8111-111111111111"
	secretID = "sec-aaaaaaaaaa"
)

type fakeServer struct {
	secretv1.UnimplementedSecretServiceServer
	added                      []byte
	addedTo                    string
	deleted, restored, destroy int
	listedDeleted              bool
	reads, staleUpdates        int
	updated                    *secretv1.UpdateSecretRequest
}

func (f *fakeServer) GetSecret(context.Context, *secretv1.GetSecretRequest) (*secretv1.Secret, error) {
	f.reads++
	return &secretv1.Secret{SecretId: secretID, Name: "db-password", Etag: strconv.Itoa(f.reads)}, nil
}

func (f *fakeServer) UpdateSecret(_ context.Context, req *secretv1.UpdateSecretRequest) (*secretv1.Secret, error) {
	if f.staleUpdates > 0 {
		f.staleUpdates--
		return nil, status.Error(codes.Aborted, "etag mismatch")
	}
	f.updated = req
	return &secretv1.Secret{SecretId: secretID, Name: "db-password"}, nil
}

func (f *fakeServer) ListSecrets(_ context.Context, req *secretv1.ListSecretsRequest) (*secretv1.ListSecretsResponse, error) {
	f.listedDeleted = f.listedDeleted || req.ShowDeleted
	return &secretv1.ListSecretsResponse{Secrets: []*secretv1.Secret{{SecretId: secretID, Name: "db-password"}}}, nil
}

func (f *fakeServer) AddSecretVersion(_ context.Context, req *secretv1.AddSecretVersionRequest) (*secretv1.SecretVersion, error) {
	f.added, f.addedTo = req.Data, req.SecretId
	return &secretv1.SecretVersion{SecretId: req.SecretId, Version: 3, State: secretv1.SecretVersionState_SECRET_VERSION_STATE_ENABLED}, nil
}

func (f *fakeServer) DeleteSecret(context.Context, *secretv1.DeleteSecretRequest) (*secretv1.DeleteSecretResponse, error) {
	f.deleted++
	return &secretv1.DeleteSecretResponse{Secret: &secretv1.Secret{SecretId: secretID, Name: "db-password"}}, nil
}

func (f *fakeServer) RestoreSecret(context.Context, *secretv1.RestoreSecretRequest) (*secretv1.Secret, error) {
	f.restored++
	return &secretv1.Secret{SecretId: secretID, Name: "db-password"}, nil
}

func (f *fakeServer) DestroySecretVersion(context.Context, *secretv1.DestroySecretVersionRequest) (*secretv1.SecretVersion, error) {
	f.destroy++
	return &secretv1.SecretVersion{Version: 1}, nil
}

func (f *fakeServer) AccessSecretVersion(_ context.Context, req *secretv1.AccessSecretVersionRequest) (*secretv1.AccessSecretVersionResponse, error) {
	return &secretv1.AccessSecretVersionResponse{Data: []byte("p@ss\x00word " + req.SecretName), Version: req.Version}, nil
}

type harness struct {
	f   *cmdutil.Factory
	out *bytes.Buffer
	srv *fakeServer
}

func newHarness(t *testing.T, stdin string) harness {
	t.Helper()
	srv := &fakeServer{}
	f, out := clitest.NewFactory(t, func(s *grpc.Server) { secretv1.RegisterSecretServiceServer(s, srv) })
	f.IOStreams.In = bytes.NewReader([]byte(stdin))
	return harness{f: f, out: out, srv: srv}
}

func (h harness) run(t *testing.T, args ...string) error {
	t.Helper()
	return clitest.Exec(t, clitest.NewRootCmd(secret.NewCommand(h.f)), h.out, append(args, "--project", project)...)
}

func TestAccessWritesOnlyTheValue(t *testing.T) {
	h := newHarness(t, "")

	err := h.run(t, "secrets", "access", "db-password")

	require.NoError(t, err)
	require.Equal(t, "p@ss\x00word db-password", h.out.String(), "no header, newline or formatting")
}

func TestAddVersionReadsTheValueFromStdinUnchanged(t *testing.T) {
	h := newHarness(t, "line1\nline2\n")

	err := h.run(t, "secrets", "versions", "add", "db-password", "--data-file", "-")

	require.NoError(t, err)
	require.Equal(t, "line1\nline2\n", string(h.srv.added))
	require.Equal(t, secretID, h.srv.addedTo, "the name was resolved")
	require.NotContains(t, h.out.String(), "line1")
}

func TestAddVersionReadsTheValueFromAFile(t *testing.T) {
	h := newHarness(t, "")
	path := filepath.Join(t.TempDir(), "value")
	require.NoError(t, os.WriteFile(path, []byte("from-file"), 0o600))

	err := h.run(t, "secrets", "versions", "add", secretID, "--data-file", path)

	require.NoError(t, err)
	require.Equal(t, "from-file", string(h.srv.added))
}

func TestAddVersionHasNoWayToPassTheValueAsAnArgument(t *testing.T) {
	h := newHarness(t, "")

	require.ErrorContains(t, h.run(t, "secrets", "versions", "add", "db-password"), "data-file")
	require.Error(t, h.run(t, "secrets", "versions", "add", "db-password", "hunter2"))
	require.Error(t, h.run(t, "secrets", "versions", "add", "db-password", "--data", "hunter2"))
	require.Nil(t, h.srv.added)
}

func TestDestructiveCommandsNeedConfirmation(t *testing.T) {
	h := newHarness(t, "") // not a terminal

	require.ErrorIs(t, h.run(t, "secrets", "delete", "db-password"), cmdutil.ErrConfirmationRequired)
	require.ErrorIs(t, h.run(t, "secrets", "versions", "destroy", "db-password", "1"), cmdutil.ErrConfirmationRequired)
	require.Zero(t, h.srv.deleted+h.srv.destroy)

	require.NoError(t, h.run(t, "secrets", "delete", "db-password", "--yes"))
	require.NoError(t, h.run(t, "secrets", "versions", "destroy", "db-password", "1", "--yes"))
	require.Equal(t, 1, h.srv.deleted)
	require.Equal(t, 1, h.srv.destroy)
}

func TestRestoreFindsDeletedSecretsByName(t *testing.T) {
	h := newHarness(t, "")

	require.NoError(t, h.run(t, "secrets", "restore", "db-password"))

	require.True(t, h.srv.listedDeleted)
	require.Equal(t, 1, h.srv.restored)
}

func TestVersionArgumentMustBeAPositiveNumber(t *testing.T) {
	h := newHarness(t, "")

	require.ErrorContains(t, h.run(t, "secrets", "versions", "disable", "db-password", "latest"), "version")
	require.ErrorContains(t, h.run(t, "secrets", "versions", "enable", "db-password", "0"), "version")
}

func TestUpdateSendsTheEtagItReadAndReadsAgainWhenItWasStale(t *testing.T) {
	h := newHarness(t, "")
	h.srv.staleUpdates = 1

	err := h.run(t, "secrets", "update", "db-password", "--description", "d")

	require.NoError(t, err)
	require.Equal(t, 2, h.srv.reads)
	require.Equal(t, "2", h.srv.updated.GetResource().GetEtag(), "the etag of the second read")
}
