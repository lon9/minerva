package build_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/build"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
)

// fakeApplicationServer lists one Application ("web", app-1) so --application
// can be resolved from a name or an id.
type fakeApplicationServer struct {
	applicationv1.UnimplementedApplicationServiceServer
}

func (fakeApplicationServer) ListApplications(context.Context, *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
	return &applicationv1.ListApplicationsResponse{Applications: []*applicationv1.Application{{ApplicationId: "app-1", Name: "web"}}}, nil
}

// newTestFactory starts a real loopback TCP gRPC server registering srv,
// wires a *cmdutil.Factory at a "default" profile pointing at it (backed by
// an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to. Mirrors cli/pkg/project/testutil_test.go's precedent.
func newTestFactory(t *testing.T, srv buildv1.BuildServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		buildv1.RegisterBuildServiceServer(grpcSrv, srv)
		applicationv1.RegisterApplicationServiceServer(grpcSrv, fakeApplicationServer{})
	})
}

// newTestRootCmd wraps build.NewCommand(f) with the global
// --output/--verbose persistent flags that cli/cmd/minerva/main.go
// registers on the real root command, so leaf commands' cmdutil functions
// have something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(build.NewCommand(f))
}

// execBuildCommand runs `minerva <args...>` against f's command tree
// and returns any error; stdout is the buffer newTestFactory returned.
func execBuildCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
