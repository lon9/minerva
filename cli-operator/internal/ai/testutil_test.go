package ai_test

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

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/ai"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/sdk/go/auth"
)

// newTestFactory mirrors cli-operator/internal/metering/testutil_test.go: a
// loopback gRPC server registering srv and a factory pointed at it. stdin
// feeds the commands that read the API key from standard input.
func newTestFactory(t *testing.T, srv aiv1.AiOperatorServiceServer, stdin string) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	aiv1.RegisterAiOperatorServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)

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
		IOStreams:       cmdutil.IOStreams{In: strings.NewReader(stdin), Out: stdout, ErrOut: stdout},
	}, stdout
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "minerva-operator", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	root.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	root.AddCommand(ai.NewCommand(f))
	root.SetOut(stdout)
	root.SetArgs(args)
	return root.ExecuteContext(context.Background())
}
