package domain_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/domain"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

// fakeApplicationServer lists one Application ("web", app-1) so --application
// can be resolved from a name or an id.
type fakeApplicationServer struct {
	applicationv1.UnimplementedApplicationServiceServer
}

func (fakeApplicationServer) ListApplications(context.Context, *applicationv1.ListApplicationsRequest) (*applicationv1.ListApplicationsResponse, error) {
	return &applicationv1.ListApplicationsResponse{Applications: []*applicationv1.Application{{ApplicationId: "app-1", Name: "web"}}}, nil
}

// fakeFunctionServer lists one Function ("hello"), for --function.
type fakeFunctionServer struct {
	functionv1.UnimplementedFunctionServiceServer
}

func (fakeFunctionServer) ListFunctions(context.Context, *functionv1.ListFunctionsRequest) (*functionv1.ListFunctionsResponse, error) {
	return &functionv1.ListFunctionsResponse{Functions: []*functionv1.Function{{FunctionId: "fn-1", Name: "hello"}}}, nil
}

// newTestFactory starts a real loopback gRPC server registering srv (and the
// Application lookup), and returns a Factory pointed at it with the stdout
// buffer its commands write to.
func newTestFactory(t *testing.T, srv routingv1.RoutingServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		routingv1.RegisterRoutingServiceServer(grpcSrv, srv)
		applicationv1.RegisterApplicationServiceServer(grpcSrv, fakeApplicationServer{})
		functionv1.RegisterFunctionServiceServer(grpcSrv, fakeFunctionServer{})
	})
}

// newTestRootCmd wraps domain.NewCommand(f) with the global
// --output/--verbose persistent flags that cli/cmd/minerva/main.go
// registers on the real root command, so leaf commands' cmdutil functions
// have something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	root := &cobra.Command{Use: "minerva", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringP(cmdutil.FlagOutput, "o", "", "")
	root.PersistentFlags().Bool(cmdutil.FlagVerbose, false, "")
	root.AddCommand(domain.NewCommand(f))
	return root
}

// execDomainCommand runs `minerva <args...>` against f's command tree
// and returns any error; stdout is the buffer newTestFactory returned.
func execDomainCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	root := newTestRootCmd(f)
	root.SetOut(stdout)
	root.SetArgs(args)
	return root.ExecuteContext(context.Background())
}
