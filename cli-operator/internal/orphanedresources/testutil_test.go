package orphanedresources_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli-operator/internal/opfactory"
	"github.com/lon9/minerva/cli-operator/internal/optest"
	"github.com/lon9/minerva/cli-operator/internal/orphanedresources"
	"github.com/lon9/minerva/cli/pkg/clitest"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// newTestFactory mirrors cli-operator/internal/bootstrap/testutil_test.go's
// own precedent: a real loopback TCP gRPC server registering admin, an
// *opfactory.Factory pointed at it, and the stdout buffer its commands
// write to.
func newTestFactory(t *testing.T, admin applicationv1.ApplicationPlatformAdminServiceServer) (f *opfactory.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return optest.NewFactory(t, func(srv *grpc.Server) {
		applicationv1.RegisterApplicationPlatformAdminServiceServer(srv, admin)
	})
}

func newTestRootCmd(f *opfactory.Factory) *cobra.Command {
	return optest.NewRootCmd(orphanedresources.NewCommand(f))
}

func execCommand(t *testing.T, f *opfactory.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}

func mustTime(s string) time.Time {
	ts, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return ts
}
