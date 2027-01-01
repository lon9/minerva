package kv_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/sdk/go/kv"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering srv and returns a *kv.Client
// dialed against it.
func newTestClient(t *testing.T, srv kvv1.KVServiceServer, opts ...kv.Option) *kv.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	kvv1.RegisterKVServiceServer(grpcSrv, srv)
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

	return kv.NewClient(conn, opts...)
}
