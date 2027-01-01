package notifications_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/notifications"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/sdk/go/auth"
)

// newTestFactory mirrors cli-operator/internal/domains/testutil_test.go: a
// real loopback TCP gRPC server registering admin, an *opfactory.Factory
// pointed at it, and the stdout buffer its commands write to.
func newTestFactory(t *testing.T, admin notificationv1.NotificationPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := grpc.NewServer()
	notificationv1.RegisterNotificationPlatformAdminServiceServer(srv, admin)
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

func newTestRootCmd(f *opfactory.Factory) *cobra.Command {
	root := &cobra.Command{Use: "minerva-operator", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	root.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	root.AddCommand(notifications.NewCommand(f))
	return root
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root := newTestRootCmd(f)
	root.SetOut(stdout)
	root.SetArgs(args)
	return root.ExecuteContext(context.Background())
}
