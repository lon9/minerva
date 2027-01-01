package operator

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
)

func TestNewClient_RequiresEndpoint(t *testing.T) {
	// Act
	_, err := NewClient(context.Background())

	// Assert
	if err == nil {
		t.Fatal("NewClient() with no endpoint and no dial options: want error, got nil")
	}
}

func TestNewClient_WiresPlatformAdminFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	iamv1.RegisterIamPlatformAdminServiceServer(srv, stubPlatformAdminServer{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	ctx := context.Background()
	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithStaticToken("test-token"),
		withDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	got, err := client.PlatformAdmin.WhoAmI(ctx)

	// Assert
	if err != nil {
		t.Fatalf("client.PlatformAdmin.WhoAmI: %v", err)
	}
	if got.UserId != "u1" {
		t.Errorf("WhoAmI().UserId = %q, want %q", got.UserId, "u1")
	}
}

type stubPlatformAdminServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
}

func (stubPlatformAdminServer) WhoAmI(context.Context, *iamv1.WhoAmIRequest) (*iamv1.WhoAmIResponse, error) {
	return &iamv1.WhoAmIResponse{UserId: "u1"}, nil
}

func TestNewClient_WiresProjectPlatformFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	projectv1.RegisterProjectPlatformAdminServiceServer(srv, stubProjectPlatformAdminServer{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	ctx := context.Background()
	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithStaticToken("test-token"),
		withDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	_, err = client.ProjectPlatform.EnableCoreServicesForInternalProject(ctx)

	// Assert
	if err != nil {
		t.Fatalf("client.ProjectPlatform.EnableCoreServicesForInternalProject: %v", err)
	}
}

type stubProjectPlatformAdminServer struct {
	projectv1.UnimplementedProjectPlatformAdminServiceServer
}

func (stubProjectPlatformAdminServer) EnableCoreServicesForInternalProject(context.Context, *projectv1.EnableCoreServicesForInternalProjectRequest) (*projectv1.EnableCoreServicesForInternalProjectResponse, error) {
	return &projectv1.EnableCoreServicesForInternalProjectResponse{}, nil
}

func TestNewClient_WiresApplicationPlatformFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	applicationv1.RegisterApplicationPlatformAdminServiceServer(srv, stubApplicationPlatformAdminServer{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	ctx := context.Background()
	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithStaticToken("test-token"),
		withDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	resp, err := client.ApplicationPlatform.ListOrphanedResources(ctx)

	// Assert
	if err != nil {
		t.Fatalf("client.ApplicationPlatform.ListOrphanedResources: %v", err)
	}
	if !resp.GetTruncated() {
		t.Errorf("truncated = false, want the stub's response passed through")
	}
}

type stubApplicationPlatformAdminServer struct {
	applicationv1.UnimplementedApplicationPlatformAdminServiceServer
}

func (stubApplicationPlatformAdminServer) ListOrphanedResources(context.Context, *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error) {
	return &applicationv1.ListOrphanedResourcesResponse{Truncated: true}, nil
}

func TestNewClient_WiresRoutingPlatformFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	routingv1.RegisterRoutingPlatformAdminServiceServer(srv, stubRoutingPlatformAdminServer{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	ctx := context.Background()
	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithStaticToken("test-token"),
		withDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	b, err := client.RoutingPlatform.BlockHostname(ctx, "evil.example.com", "abuse")

	// Assert
	if err != nil {
		t.Fatalf("client.RoutingPlatform.BlockHostname: %v", err)
	}
	if b.GetHostname() != "evil.example.com" {
		t.Errorf("hostname = %q, want the stub's response passed through", b.GetHostname())
	}
}

type stubRoutingPlatformAdminServer struct {
	routingv1.UnimplementedRoutingPlatformAdminServiceServer
}

func (stubRoutingPlatformAdminServer) BlockHostname(_ context.Context, r *routingv1.BlockHostnameRequest) (*routingv1.BlockedHostname, error) {
	return &routingv1.BlockedHostname{Hostname: r.Hostname}, nil
}

type stubTokenSource struct{ token string }

func (s stubTokenSource) Token(context.Context) (string, error) {
	return s.token, nil
}

func TestNewClient_WithTokenSourceAttachesResolvedTokenAndExposesConn(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		return handler(ctx, req)
	}))
	iamv1.RegisterIamPlatformAdminServiceServer(srv, stubPlatformAdminServer{})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	ctx := context.Background()
	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithTokenSource(stubTokenSource{token: "resolved-token"}),
		withDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return lis.DialContext(ctx)
		})),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	if client.Conn() == nil {
		t.Fatal("client.Conn() = nil, want a *grpc.ClientConn")
	}
	got, err := client.PlatformAdmin.WhoAmI(ctx)

	// Assert
	if err != nil {
		t.Fatalf("client.PlatformAdmin.WhoAmI: %v", err)
	}
	if got.UserId != "u1" {
		t.Errorf("WhoAmI().UserId = %q, want %q", got.UserId, "u1")
	}
}
