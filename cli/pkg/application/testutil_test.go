package application_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/application"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// newTestFactory starts a real loopback TCP gRPC server registering srv,
// wires a *cmdutil.Factory at a "default" profile pointing at it (backed by
// an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to. Mirrors cli/pkg/project/testutil_test.go's precedent.
func newTestFactory(t *testing.T, srv applicationv1.ApplicationServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return newTestFactoryWithJobs(t, srv, applicationv1.UnimplementedJobServiceServer{})
}

// newTestFactoryWithJobs is newTestFactory that also serves JobService from jobs.
func newTestFactoryWithJobs(t *testing.T, srv applicationv1.ApplicationServiceServer, jobs applicationv1.JobServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		applicationv1.RegisterApplicationServiceServer(grpcSrv, srv)
		applicationv1.RegisterJobServiceServer(grpcSrv, jobs)
	})
}

// newTestRootCmd wraps application.NewCommand(f) with the global
// --output/--verbose persistent flags that cli/cmd/minerva/main.go
// registers on the real root command, so leaf commands' cmdutil functions
// have something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(application.NewCommand(f), application.NewJobsCommand(f))
}

// execApplicationCommand runs `minerva <args...>` against f's command tree
// and returns any error; stdout is the buffer newTestFactory returned.
func execApplicationCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}

// appID is an Application id in the UUID form the server issues; a command
// argument of any other shape is resolved as a name.
const appID = "0b0f8a3e-6c7d-4a52-9d57-3f1c2f6a9b11"

// jobID is a Job id in the UUID form the server issues.
const jobID = "5d1e9c42-83b0-4f0e-a1c7-2b7a4e9d6c33"
