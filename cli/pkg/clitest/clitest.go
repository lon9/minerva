// Package clitest holds the test harness shared by the cli/pkg/* command
// packages: a *cmdutil.Factory wired to a real loopback gRPC server, and a
// root command carrying the global flags cli/cmd/minerva/main.go registers.
package clitest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
	"github.com/lon9/minerva/sdk/go/auth"
)

// NewFactory starts a real loopback TCP gRPC server whose services register
// installs, wires a *cmdutil.Factory at a "default" profile pointing at it
// (backed by an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to.
func NewFactory(t *testing.T, register func(*grpc.Server)) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	configPath, credsPath, stdout := Setup(t, register)
	return &cmdutil.Factory{
		ConfigPath:      func() (string, error) { return configPath, nil },
		CredentialsPath: func() (string, error) { return credsPath, nil },
		IOStreams:       cmdutil.IOStreams{In: bytes.NewReader(nil), Out: stdout, ErrOut: stdout},
	}, stdout
}

// Setup is NewFactory's server-and-files half, for factories of another type
// (cli-operator's *opfactory.Factory): it starts the loopback gRPC server,
// the fake OAuth2 token endpoint, and writes the "default" profile and
// ServiceAccount credential, returning their paths and the stdout buffer.
func Setup(t *testing.T, register func(*grpc.Server)) (configPath, credsPath string, stdout *bytes.Buffer) {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	srv := grpc.NewServer()
	register(srv)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "test-token", "expires_in": 600})
	}))
	t.Cleanup(tokenSrv.Close)

	configPath = filepath.Join(t.TempDir(), "config.yaml")
	if err := (&config.Store{Path: configPath}).CreateProfile("default", config.Profile{
		Endpoint: lis.Addr().String(),
		TokenURL: tokenSrv.URL,
	}); err != nil {
		t.Fatalf("CreateProfile: %v", err)
	}
	credsPath = filepath.Join(t.TempDir(), "credentials.json")
	if err := (&auth.Store{Path: credsPath}).Save("default", auth.Credentials{
		ServiceAccountClientID:     "sa-id",
		ServiceAccountClientSecret: "sa-secret",
	}); err != nil {
		t.Fatalf("Save credentials: %v", err)
	}

	return configPath, credsPath, &bytes.Buffer{}
}

// NewRootCmd wraps cmds with the global --output/--verbose persistent flags
// that cli/cmd/minerva/main.go registers on the real root command, so leaf
// commands' cmdutil functions have something to read in these tests too.
func NewRootCmd(cmds ...*cobra.Command) *cobra.Command {
	return NewNamedRootCmd("minerva", cmds...)
}

// NewNamedRootCmd is NewRootCmd with a custom root command name
// (cli-operator's binary is minerva-operator).
func NewNamedRootCmd(use string, cmds ...*cobra.Command) *cobra.Command {
	root := &cobra.Command{Use: use, SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(cmds...)
	return root
}

// Exec runs `minerva <args...>` against root and returns any error; stdout is
// the buffer NewFactory returned.
func Exec(t *testing.T, root *cobra.Command, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root.SetOut(stdout)
	root.SetArgs(args)
	return root.ExecuteContext(context.Background())
}

// ExecSplit is Exec with stderr in a buffer of its own, for checking what a script reads.
func ExecSplit(root *cobra.Command, args ...string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err = root.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

// Document decodes stdout as exactly one JSON object and returns it.
func Document(t *testing.T, stdout string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, stdout)
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout holds more than one document:\n%s", stdout)
	}
	return doc
}
