package project_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/project"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// newTestFactory starts a real loopback TCP gRPC server registering srv,
// wires a *cmdutil.Factory at a "default" profile pointing at it (backed by
// an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to. Mirrors cli/pkg/iam/testutil_test.go's precedent
// (sdk/go's bufconn dial injection is unexported, so integration tests go
// over a real loopback socket instead).
func newTestFactory(t *testing.T, srv projectv1.ProjectServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		projectv1.RegisterProjectServiceServer(grpcSrv, srv)
	})
}

// newTestRootCmd wraps project.NewCommand(f) with the global
// --output/--verbose persistent flags that cli/cmd/minerva/main.go
// registers on the real root command, so leaf commands' cmdutil functions
// have something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(project.NewCommand(f))
}

// execProjectCommand runs `minerva <args...>` against f's command tree and
// returns any error; stdout is the buffer newTestFactory returned.
func execProjectCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}

// envID is an Environment id in the UUID form the server issues; a command
// argument of any other shape is resolved as a name.
const envID = "3e8a1f57-2c64-4b9e-b0d1-6f4a7c9e2a85"

// orgID is an Organization id in the UUID form the server issues; a --organization value of any
// other shape is resolved as a name.
const orgID = "9b2f6d3c-5a41-4c7e-8e10-3d5f7a9c1b24"
