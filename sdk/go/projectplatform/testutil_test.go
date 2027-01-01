package projectplatform_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/sdk/go/projectplatform"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering the
// given ProjectPlatformAdminServiceServer, and returns a
// *projectplatform.Client dialed against it - mirrors
// sdk/go/platformadmin/testutil_test.go's identically-shaped helper.
func newTestClient(t *testing.T, admin projectv1.ProjectPlatformAdminServiceServer) *projectplatform.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	projectv1.RegisterProjectPlatformAdminServiceServer(srv, admin)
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

	return projectplatform.NewClient(conn)
}
