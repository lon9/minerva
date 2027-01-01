package trustedsystemservices_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/trustedsystemservices"
	"github.com/lon9/minerva/cli/pkg/clitest"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// newTestFactory mirrors cli-operator/internal/bootstrap/testutil_test.go's
// own precedent: a real loopback TCP gRPC server registering admin, an
// *opfactory.Factory pointed at it, and the stdout buffer its commands
// write to.
func newTestFactory(t *testing.T, admin iamv1.IamPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		iamv1.RegisterIamPlatformAdminServiceServer(srv, admin)
	})
}

func newTestRootCmd(f *opfactory.Factory) *cobra.Command {
	return optest.NewRootCmd(trustedsystemservices.NewCommand(f))
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
