package functionplatform_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	"github.com/lon9/minerva/sdk/go/functionplatform"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering the
// given FunctionPlatformAdminServiceServer and returns a
// *functionplatform.Client dialed against it - mirrors
// sdk/go/routingplatform/testutil_test.go's identically-shaped helper.
func newTestClient(t *testing.T, admin functionv1.FunctionPlatformAdminServiceServer) *functionplatform.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	functionv1.RegisterFunctionPlatformAdminServiceServer(srv, admin)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return functionplatform.NewClient(conn)
}
