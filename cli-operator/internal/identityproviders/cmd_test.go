package identityproviders_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli-operator/internal/identityproviders"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type fakeAdmin struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer

	existing []*iamv1.IdentityProvider
	listErr  error

	gotCreate     *iamv1.CreateIdentityProviderRequest
	gotUpdate     *iamv1.UpdateIdentityProviderRequest
	gotSetEnabled *iamv1.SetIdentityProviderEnabledRequest
	gotDeleteID   string
	rpcErr        error
}

func (f *fakeAdmin) CreateIdentityProvider(_ context.Context, req *iamv1.CreateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
	f.gotCreate = req
	if f.rpcErr != nil {
		return nil, f.rpcErr
	}
	// The real server never echoes client_secret.
	return &iamv1.IdentityProvider{IdentityProviderId: req.GetIdentityProviderId(), Type: req.GetType(), Source: "api", Enabled: req.GetEnabled()}, nil
}

func (f *fakeAdmin) UpdateIdentityProvider(_ context.Context, req *iamv1.UpdateIdentityProviderRequest) (*iamv1.IdentityProvider, error) {
	f.gotUpdate = req
	if f.rpcErr != nil {
		return nil, f.rpcErr
	}
	return &iamv1.IdentityProvider{IdentityProviderId: req.GetIdentityProviderId(), Source: "api"}, nil
}

func (f *fakeAdmin) SetIdentityProviderEnabled(_ context.Context, req *iamv1.SetIdentityProviderEnabledRequest) (*iamv1.IdentityProvider, error) {
	f.gotSetEnabled = req
	if f.rpcErr != nil {
		return nil, f.rpcErr
	}
	return &iamv1.IdentityProvider{IdentityProviderId: req.GetIdentityProviderId(), Enabled: req.GetEnabled()}, nil
}

func (f *fakeAdmin) DeleteIdentityProvider(_ context.Context, req *iamv1.DeleteIdentityProviderRequest) (*iamv1.DeleteIdentityProviderResponse, error) {
	f.gotDeleteID = req.GetIdentityProviderId()
	if f.rpcErr != nil {
		return nil, f.rpcErr
	}
	return &iamv1.DeleteIdentityProviderResponse{}, nil
}

func (f *fakeAdmin) ListIdentityProviders(context.Context, *iamv1.ListIdentityProvidersRequest) (*iamv1.ListIdentityProvidersResponse, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return &iamv1.ListIdentityProvidersResponse{Providers: f.existing}, nil
}

func newTestFactory(t *testing.T, admin iamv1.IamPlatformAdminServiceServer) (*opfactory.Factory, *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, admin)
	})
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root := optest.NewRootCmd(identityproviders.NewCommand(f))
	return clitest.Exec(t, root, stdout, append([]string{"identity-providers"}, args...)...)
}

func writeSecretFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestCreate_ReadsSecretFromFileAndSendsFields(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)
	secretFile := writeSecretFile(t, "s3cret\n")

	// Act
	err := execCommand(t, f, stdout, "create",
		"--id", "corp", "--type", "oidc", "--display-name", "Corp", "--issuer", "https://idp.example",
		"--client-id", "cid", "--client-secret-file", secretFile, "--scope", "openid", "--scope", "email")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotCreate
	if got.GetIdentityProviderId() != "corp" || got.GetType() != "oidc" || got.GetIssuer() != "https://idp.example" || got.GetClientId() != "cid" {
		t.Errorf("CreateIdentityProvider got %+v", got)
	}
	if got.GetClientSecret() != "s3cret" {
		t.Errorf("ClientSecret = %q, want trailing newline trimmed", got.GetClientSecret())
	}
	if len(got.GetScopes()) != 2 || got.GetScopes()[1] != "email" {
		t.Errorf("Scopes = %v, want [openid email]", got.GetScopes())
	}
	if !got.GetEnabled() {
		t.Error("Enabled = false, want true by default")
	}
	if strings.Contains(stdout.String(), "s3cret") {
		t.Errorf("output %q must not contain the secret", stdout.String())
	}
}

func TestCreate_DisabledFlag(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "create", "--id", "gh", "--type", "github", "--client-id", "cid",
		"--client-secret-file", writeSecretFile(t, "x"), "--enabled=false")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if admin.gotCreate.GetEnabled() {
		t.Error("Enabled = true, want false")
	}
}

func TestCreate_MissingSecretFileDoesNotCallServer(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "create", "--id", "corp", "--type", "oidc", "--client-id", "cid",
		"--client-secret-file", filepath.Join(t.TempDir(), "absent"))

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
	if admin.gotCreate != nil {
		t.Error("CreateIdentityProvider was called despite an unreadable secret file")
	}
}

func TestCreate_EmptySecretFileIsRejected(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "create", "--id", "corp", "--type", "oidc", "--client-id", "cid",
		"--client-secret-file", writeSecretFile(t, "\n"))

	// Assert
	if err == nil {
		t.Fatal("Execute: want error for an empty secret, got nil")
	}
	if admin.gotCreate != nil {
		t.Error("CreateIdentityProvider was called with an empty secret")
	}
}

func TestCreate_PropagatesServerError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{rpcErr: status.Error(codes.PermissionDenied, "denied")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "create", "--id", "corp", "--type", "oidc", "--client-id", "cid",
		"--client-secret-file", writeSecretFile(t, "x"))

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestUpdate_SendsOnlyTheChangedFlagsInTheMask(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{existing: []*iamv1.IdentityProvider{{IdentityProviderId: "corp", Etag: "v7"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "update", "--id", "corp", "--display-name", "New")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	got := admin.gotUpdate
	if got.GetResource().GetEtag() != "v7" {
		t.Errorf("etag = %q, want the provider's current one", got.GetResource().GetEtag())
	}
	if paths := got.GetUpdateMask().GetPaths(); len(paths) != 1 || paths[0] != "display_name" {
		t.Errorf("update_mask = %v, want [display_name]", paths)
	}
	if got.GetResource().GetDisplayName() != "New" {
		t.Errorf("DisplayName = %q, want New", got.GetResource().GetDisplayName())
	}
	if got.GetResource().GetClientSecret() != "" {
		t.Errorf("ClientSecret = %q, want empty so the server keeps the stored secret", got.GetResource().GetClientSecret())
	}
}

func TestUpdate_RotatesSecretFromFile(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{existing: []*iamv1.IdentityProvider{{IdentityProviderId: "corp", Etag: "v7"}}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "update", "--id", "corp", "--client-secret-file", writeSecretFile(t, "n3w\n"))

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if admin.gotUpdate.GetResource().GetClientSecret() != "n3w" {
		t.Errorf("ClientSecret = %q, want n3w", admin.gotUpdate.GetResource().GetClientSecret())
	}
	if paths := admin.gotUpdate.GetUpdateMask().GetPaths(); len(paths) != 1 || paths[0] != "client_secret" {
		t.Errorf("update_mask = %v, want [client_secret]", paths)
	}
}

func TestUpdate_WithoutAnyFieldFlagFailsWithoutCallingServer(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "update", "--id", "corp")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
	if admin.gotUpdate != nil {
		t.Error("UpdateIdentityProvider was called with nothing to update")
	}
}

func TestEnableAndDisable_SetFlag(t *testing.T) {
	for _, tc := range []struct {
		sub  string
		want bool
	}{{"enable", true}, {"disable", false}} {
		t.Run(tc.sub, func(t *testing.T) {
			// Arrange
			admin := &fakeAdmin{}
			f, stdout := newTestFactory(t, admin)

			// Act
			err := execCommand(t, f, stdout, tc.sub, "--id", "corp")

			// Assert
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if admin.gotSetEnabled.GetIdentityProviderId() != "corp" || admin.gotSetEnabled.GetEnabled() != tc.want {
				t.Errorf("SetIdentityProviderEnabled got %+v, want id=corp enabled=%v", admin.gotSetEnabled, tc.want)
			}
		})
	}
}

func TestDelete_WithYesCallsServer(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "delete", "--id", "corp", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if admin.gotDeleteID != "corp" {
		t.Errorf("DeleteIdentityProvider id = %q, want corp", admin.gotDeleteID)
	}
}

func TestDelete_PropagatesFailedPrecondition(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{rpcErr: status.Error(codes.FailedPrecondition, "last enabled provider")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "delete", "--id", "corp", "--yes")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestList_PrintsProviders(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{existing: []*iamv1.IdentityProvider{
		{IdentityProviderId: "corp", Type: "oidc", DisplayName: "Corp", Source: "config", Enabled: true},
		{IdentityProviderId: "gh", Type: "github", Source: "api"},
	}}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, want := range []string{"corp", "oidc", "config", "gh", "github", "api"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output %q missing %q", stdout.String(), want)
		}
	}
}

func TestList_PropagatesError(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{listErr: status.Error(codes.PermissionDenied, "denied")}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "list")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestUpdate_UnknownProviderFailsWithoutUpdating(t *testing.T) {
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	err := execCommand(t, f, stdout, "update", "--id", "absent", "--display-name", "New")

	if err == nil || admin.gotUpdate != nil {
		t.Fatalf("Execute = %v, update sent = %v; want an error and no update", err, admin.gotUpdate != nil)
	}
}
