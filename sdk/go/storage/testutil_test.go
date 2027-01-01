package storage_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/storage"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering srv,
// and returns a *storage.Client dialed against it
// (docs/design/cli-sdk-design.md 10 章: unit tests exercise the real gRPC path with
// no network I/O), mirroring sdk/go/application/testutil_test.go.
func newTestClient(t *testing.T, srv storagev1.StorageServiceServer) *storage.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	storagev1.RegisterStorageServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)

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

	return storage.NewClient(conn)
}
