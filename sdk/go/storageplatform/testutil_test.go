package storageplatform_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/storageplatform"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering the
// given StoragePlatformAdminServiceServer and returns a
// *storageplatform.Client dialed against it.
func newTestClient(t *testing.T, admin storagev1.StoragePlatformAdminServiceServer) *storageplatform.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	storagev1.RegisterStoragePlatformAdminServiceServer(srv, admin)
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

	return storageplatform.NewClient(conn)
}
