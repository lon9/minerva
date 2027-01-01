package nodeagent_test

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

// notification-worker stops retrying a fan-out only on InvalidArgument, and it
// calls IAM Authz through the Node Agent, which wraps the backend's error. The
// code must survive that hop.
func TestServer_CheckPermissionForPrincipals_keepsTheBackendStatusCodeOverGRPC(t *testing.T) {
	// Arrange
	backend := &fakeBackend{
		checkPermissionForPrincipalsFn: func(*iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
			return nil, status.Error(codes.InvalidArgument, "unknown permission key")
		},
	}
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	iamv1.RegisterIamAuthzServiceServer(srv, nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute)))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	// Act
	_, err = iamv1.NewIamAuthzServiceClient(conn).CheckPermissionForPrincipals(context.Background(), &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId: "p", Principals: []*iamv1.Principal{principal()}, PermissionKey: "nope.notifications.receive",
	})

	// Assert
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("code = %v (%v), want InvalidArgument", status.Code(err), err)
	}
}
