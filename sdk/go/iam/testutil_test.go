package iam_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/sdk/go/iam"
)

// newTestClient starts an in-memory gRPC server (bufconn) registering
// whichever of admin/authz is non-nil, and returns an *iam.Client dialed
// against it (docs/design/cli-sdk-design.md 10 章: unit tests exercise the real
// gRPC path with no network I/O). Passing nil for a service is fine as long
// as the test only exercises the other one.
func newTestClient(t *testing.T, admin iamv1.IamAdminServiceServer, authz iamv1.IamAuthzServiceServer) *iam.Client {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	if admin != nil {
		iamv1.RegisterIamAdminServiceServer(srv, admin)
	}
	if authz != nil {
		iamv1.RegisterIamAuthzServiceServer(srv, authz)
	}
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

	return iam.NewClient(conn)
}
