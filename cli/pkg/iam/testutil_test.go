package iam_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/iam"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// newTestFactory starts a real loopback TCP gRPC server registering
// whichever of admin/authz is non-nil, wires a *cmdutil.Factory at a
// "default" profile pointing at it (backed by an httptest OAuth2 token
// endpoint and a persisted ServiceAccount credential, mirroring
// cli/pkg/cmdutil/factory_test.go), and returns the Factory alongside
// the stdout buffer its commands write to. sdk/go's bufconn dial injection
// is unexported (cli/pkg/cmdutil/factory_test.go's own precedent), so
// every cli/pkg/iam integration test goes over a real loopback socket
// instead.
func newTestFactory(t *testing.T, admin iamv1.IamAdminServiceServer, authz iamv1.IamAuthzServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(srv *grpc.Server) {
		if admin != nil {
			iamv1.RegisterIamAdminServiceServer(srv, admin)
		}
		if authz != nil {
			iamv1.RegisterIamAuthzServiceServer(srv, authz)
		}
	})
}

// newTestRootCmd wraps iam.NewCommand(f) with the global --output/--verbose
// persistent flags (design doc 7 章) that cli/cmd/minerva/main.go registers
// on the real root command, so leaf commands' cmdutil.OutputFormat/Verbose
// calls have something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(iam.NewCommand(f))
}

// execIAMCommand runs `minerva <args...>` against f's command tree and
// returns any error; stdout is the buffer newTestFactory returned.
func execIAMCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
