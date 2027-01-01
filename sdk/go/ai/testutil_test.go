package ai_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/sdk/go/ai"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering srv and
// returns an *ai.Client dialed against it, mirroring
// sdk/go/metering/testutil_test.go.
func newTestClient(t *testing.T, srv aiv1.AiServiceServer) *ai.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	aiv1.RegisterAiServiceServer(grpcSrv, srv)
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

	return ai.NewClient(conn)
}
