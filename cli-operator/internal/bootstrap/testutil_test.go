package bootstrap_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/bootstrap"
	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// newTestFactory starts a real loopback TCP gRPC server registering admin,
// wires an *opfactory.Factory at a "default" profile pointing at it
// (mirroring cli/pkg/iam/testutil_test.go's own precedent for cli/pkg), and
// returns the Factory alongside the stdout buffer its commands write to.
func newTestFactory(t *testing.T, admin iamv1.IamPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, admin)
	})
}

// newTestRootCmd wraps bootstrap.NewCommand(f) with the global
// --output/--verbose persistent flags cli-operator/cmd/minerva-operator's
// real root command registers, so leaf commands' cmdutil helpers have
// something to read in these tests too.
func newTestRootCmd(f *opfactory.Factory) *cobra.Command {
	return optest.NewRootCmd(bootstrap.NewCommand(f))
}

// execCommand runs `minerva-operator <args...>` against f's command tree
// and returns any error; stdout is the buffer newTestFactory returned.
func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
