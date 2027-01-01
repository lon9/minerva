package metering_test

import (
	"bytes"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/metering"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

// newTestFactory mirrors cli/pkg/workloadobs/testutil_test.go.
func newTestFactory(t *testing.T, srv meteringv1.MeteringServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		meteringv1.RegisterMeteringServiceServer(grpcSrv, srv)
	})
}

func execUsageCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	var root = clitest.NewRootCmd(metering.NewCommand(f))
	return clitest.Exec(t, root, stdout, args...)
}
