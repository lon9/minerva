package notification_test

import (
	"bytes"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/notification"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// newTestFactory starts a real loopback TCP gRPC server registering srv,
// wires a *cmdutil.Factory at a "default" profile pointing at it (backed by
// an httptest OAuth2 token endpoint and a persisted ServiceAccount
// credential), and returns the Factory alongside the stdout buffer its
// commands write to. Mirrors cli/pkg/audit/testutil_test.go's precedent.
func newTestFactory(t *testing.T, srv notificationv1.NotificationServiceServer) (f *cmdutil.Factory, stdout *bytes.Buffer) {
	t.Helper()
	return clitest.NewFactory(t, func(grpcSrv *grpc.Server) {
		notificationv1.RegisterNotificationServiceServer(grpcSrv, srv)
	})
}

// newTestRootCmd wraps notification.NewCommand(f) with the global
// --output/--verbose persistent flags that cli/cmd/minerva/main.go registers
// on the real root command, so leaf commands' cmdutil functions have
// something to read in these tests too.
func newTestRootCmd(f *cmdutil.Factory) *cobra.Command {
	return clitest.NewRootCmd(notification.NewCommand(f))
}

// execNotificationCommand runs `minerva <args...>` against f's command tree
// and returns any error; stdout is the buffer newTestFactory returned.
func execNotificationCommand(t *testing.T, f *cmdutil.Factory, stdout *bytes.Buffer, args ...string) error {
	t.Helper()
	return clitest.Exec(t, newTestRootCmd(f), stdout, args...)
}
