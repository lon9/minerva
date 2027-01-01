package bootstrap_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/auth"
)

// fakeProjectPlatformAdmin is a minimal ProjectPlatformAdminServiceServer
// double, mirroring fakeAdmin's shape in cmd_test.go.
type fakeProjectPlatformAdmin struct {
	projectv1.UnimplementedProjectPlatformAdminServiceServer
	err error
}

func (f *fakeProjectPlatformAdmin) EnableCoreServicesForInternalProject(context.Context, *projectv1.EnableCoreServicesForInternalProjectRequest) (*projectv1.EnableCoreServicesForInternalProjectResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &projectv1.EnableCoreServicesForInternalProjectResponse{}, nil
}

// newProjectPlatformTestFactory mirrors newTestFactory (testutil_test.go),
// registering ProjectPlatformAdminService instead of
// IamPlatformAdminService: this command's fake server only needs to answer
// the one RPC it calls.
func newProjectPlatformTestFactory(t *testing.T, admin projectv1.ProjectPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := grpc.NewServer()
	projectv1.RegisterProjectPlatformAdminServiceServer(srv, admin)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "test-token", "expires_in": 600})
	}))
	t.Cleanup(tokenSrv.Close)

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := (&config.Store{Path: configPath}).CreateProfile("default", config.Profile{
		Endpoint: lis.Addr().String(),
		TokenURL: tokenSrv.URL,
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	credsPath := filepath.Join(t.TempDir(), "credentials.json")
	if err := (&auth.Store{Path: credsPath}).Save("default", auth.Credentials{
		ServiceAccountClientID:     "sa-id",
		ServiceAccountClientSecret: "sa-secret",
	}); err != nil {
		t.Fatalf("Save credentials: %v", err)
	}

	stdout = &bytes.Buffer{}
	return &opfactory.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return credsPath, nil },
		IOStreams:       cmdutil.IOStreams{In: bytes.NewReader(nil), Out: stdout, ErrOut: stdout},
	}, stdout
}

func TestEnableInternalProjectCoreServices_PrintsSuccess(t *testing.T) {
	// Arrange
	admin := &fakeProjectPlatformAdmin{}
	f, stdout := newProjectPlatformTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "bootstrap", "enable-internal-project-core-services")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "internal project") {
		t.Errorf("output = %q, want a success message mentioning the internal project", stdout.String())
	}
}

func TestEnableInternalProjectCoreServices_PropagatesFriendlyError(t *testing.T) {
	// Arrange
	admin := &fakeProjectPlatformAdmin{err: status.Error(codes.FailedPrecondition, "role not seeded")}
	f, stdout := newProjectPlatformTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "bootstrap", "enable-internal-project-core-services")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error, got nil")
	}
}

func TestEnableInternalProjectCoreServices_RejectsExtraArgs(t *testing.T) {
	// Arrange
	f, stdout := newProjectPlatformTestFactory(t, &fakeProjectPlatformAdmin{})

	// Act
	err := execCommand(t, f, stdout, "bootstrap", "enable-internal-project-core-services", "unexpected-arg")

	// Assert
	if err == nil {
		t.Fatal("Execute: want error for an unexpected positional argument, got nil")
	}
}
