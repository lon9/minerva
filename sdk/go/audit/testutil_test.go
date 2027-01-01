package audit_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/sdk/go/audit"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering srv,
// and returns an *audit.Client dialed against it (docs/design/cli-sdk-design.md 10
// 章: unit tests exercise the real gRPC path with no network I/O), mirroring
// sdk/go/project/testutil_test.go's precedent.
func newTestClient(t *testing.T, srv auditv1.AuditServiceServer) *audit.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	auditv1.RegisterAuditServiceServer(grpcSrv, srv)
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

	return audit.NewClient(conn)
}
