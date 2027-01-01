package configrevision_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/configrevision"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// newTestFactory mirrors cli/pkg/release/testutil_test.go's precedent.
func newTestFactory(t *testing.T, srv configv1.ConfigServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		configv1.RegisterConfigServiceServer(grpcSrv, srv)
	})
}

func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(configrevision.NewCommand(f))
}

func execConfigCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
