package databaseplatform_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/databaseplatform"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering the
// given DatabasePlatformAdminServiceServer and returns a
// *databaseplatform.Client dialed against it - mirrors
// sdk/go/routingplatform/testutil_test.go's identically-shaped helper.
func newTestClient(t *testing.T, admin databasev1.DatabasePlatformAdminServiceServer) *databaseplatform.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	databasev1.RegisterDatabasePlatformAdminServiceServer(srv, admin)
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

	return databaseplatform.NewClient(conn)
}
