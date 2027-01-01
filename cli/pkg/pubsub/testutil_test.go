package pubsub_test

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

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/cli/pkg/pubsub"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/sdk/go/auth"
)

// newTestFactory starts a real loopback TCP gRPC server registering srv,
// wires a *cmdutil.Factory at a "default" profile pointing at it (backed by
// an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to. Mirrors cli/pkg/project/testutil_test.go's precedent.
func newTestFactory(t *testing.T, srv pubsubv1.PubSubServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	grpcSrv := grpc.NewServer()
	pubsubv1.RegisterPubSubServiceServer(grpcSrv, srv)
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
	return &cmdutil.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return credsPath, nil },
		IOStreams:       cmdutil.IOStreams{In: bytes.NewReader(nil), Out: stdout, ErrOut: stdout},
	}, stdout
}

// newTestRootCmd wraps pubsub.NewCommand(f) with the global
// --output/--verbose persistent flags that cli/cmd/minerva/main.go
// registers on the real root command, so leaf commands' cmdutil functions
// have something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	root.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	root.AddCommand(pubsub.NewCommand(f))
	return root
}

// execPubSubCommand runs `minerva <args...>` against f's command tree
// and returns any error; stdout is the buffer newTestFactory returned.
func execPubSubCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root := newTestRootCmd(f)
	root.SetOut(stdout)
	root.SetArgs(args)
	return root.ExecuteContext(context.Background())
}

// topicID and subID are ids in the UUID form the server issues; a command
// argument of any other shape is resolved as a name.
const (
	topicID = "9a4c7e21-5b38-4c6f-8e0d-2f1b6a3c9d70"
	subID   = "c1d8f3a6-7e52-4b09-9a14-6e0b2d5f8c37"
)
