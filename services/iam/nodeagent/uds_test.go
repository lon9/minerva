package nodeagent_test

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

// TestServer_ExposedOverUnixDomainSocket proves Server can be published as a
// real gRPC service over a Unix Domain Socket end-to-end (design doc 6.4,
// Phase 7 checklist item 1), the way the Node Agent's production entrypoint
// will publish it (a hostPath-mounted socket per node, per design doc 6.3).
func TestServer_ExposedOverUnixDomainSocket(t *testing.T) {
	// Arrange: start a real gRPC server listening on a Unix socket
	backend := &fakeBackend{
		checkPermissionFn: func(in *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
			return &iamv1.CheckPermissionResponse{Allowed: in.PermissionKey == "application.deploy"}, nil
		},
	}
	srv := nodeagent.NewServer(backend, nodeagent.NewCache(10, time.Minute))

	socketPath := filepath.Join(t.TempDir(), "authz.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatalf("failed to listen on unix socket: %v", err)
	}

	grpcServer := grpc.NewServer()
	iamv1.RegisterIamAuthzServiceServer(grpcServer, srv)
	go func() { _ = grpcServer.Serve(listener) }()
	defer grpcServer.Stop()

	conn, err := grpc.NewClient(
		"unix:"+socketPath,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("failed to dial unix socket: %v", err)
	}
	defer conn.Close()
	client := iamv1.NewIamAuthzServiceClient(conn)

	// Act
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := client.CheckPermission(ctx, &iamv1.CheckPermissionRequest{
		ProjectId:     "project-1",
		Principal:     principal(),
		PermissionKey: "application.deploy",
	})

	// Assert
	if err != nil {
		t.Fatalf("CheckPermission over UDS failed: %v", err)
	}
	if !resp.Allowed {
		t.Fatalf("expected allowed=true")
	}
	if backend.checkPermissionCalls != 1 {
		t.Fatalf("expected backend to be forwarded to exactly once, got %d", backend.checkPermissionCalls)
	}
}
