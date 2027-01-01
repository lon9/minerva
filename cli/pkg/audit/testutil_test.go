package audit_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/audit"
	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// newTestFactory starts a real loopback TCP gRPC server registering srv,
// wires a *cmdutil.Factory at a "default" profile pointing at it (backed by
// an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to. Mirrors cli/pkg/project/testutil_test.go's precedent
// (sdk/go's bufconn dial injection is unexported, so integration tests go
// over a real loopback socket instead).
func newTestFactory(t *testing.T, srv auditv1.AuditServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		auditv1.RegisterAuditServiceServer(grpcSrv, srv)
	})
}

// newTestRootCmd wraps audit.NewCommand(f) with the global --output/--verbose
// persistent flags that cli/cmd/minerva/main.go registers on the real root
// command, so leaf commands' cmdutil functions have something to read in
// these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(audit.NewCommand(f))
}

// execAuditCommand runs `minerva <args...>` against f's command tree and
// returns any error; stdout is the buffer newTestFactory returned.
func execAuditCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
