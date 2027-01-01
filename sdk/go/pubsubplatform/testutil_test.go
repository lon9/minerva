package pubsubplatform_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/sdk/go/pubsubplatform"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering the
// given PubSubPlatformAdminServiceServer and returns a
// *pubsubplatform.Client dialed against it, mirroring
// sdk/go/routingplatform/testutil_test.go.
func newTestClient(t *testing.T, admin pubsubv1.PubSubPlatformAdminServiceServer) *pubsubplatform.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	pubsubv1.RegisterPubSubPlatformAdminServiceServer(srv, admin)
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

	return pubsubplatform.NewClient(conn)
}
