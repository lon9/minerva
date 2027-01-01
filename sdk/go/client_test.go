package paas

import (
	"context"
	"errors"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// newBufconnServer starts an in-memory gRPC server exposing the standard
// health service (already vendored as part of google.golang.org/grpc, so no
// extra generated stubs are needed just to exercise the connection/
// interceptor plumbing). The returned recorder captures the
// "authorization" metadata seen by the server on each unary call.
func newBufconnServer(t *testing.T) (dialer func(context.Context, string) (net.Conn, error), gotAuth *[]string) {
	t.Helper()

	lis := bufconn.Listen(1024 * 1024)
	var recorded []string
	srv := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			recorded = md.Get("authorization")
		}
		return handler(ctx, req)
	}))
	healthpb.RegisterHealthServer(srv, health.NewServer())

	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	return func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	}, &recorded
}

func TestNewClient_AttachesBearerTokenToOutgoingRequests(t *testing.T) {
	// Arrange
	dialer, gotAuth := newBufconnServer(t)
	ctx := context.Background()

	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithStaticToken("test-token"),
		withDialOptions(grpc.WithContextDialer(dialer)),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	_, err = healthpb.NewHealthClient(client.Conn()).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []string{"Bearer test-token"}
	if len(*gotAuth) != 1 || (*gotAuth)[0] != want[0] {
		t.Errorf("server saw authorization metadata = %v, want %v", *gotAuth, want)
	}
}

func TestNewClient_OmitsAuthorizationHeaderWhenNoTokenConfigured(t *testing.T) {
	// Arrange
	dialer, gotAuth := newBufconnServer(t)
	ctx := context.Background()

	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		withDialOptions(grpc.WithContextDialer(dialer)),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	_, err = healthpb.NewHealthClient(client.Conn()).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(*gotAuth) != 0 {
		t.Errorf("server saw authorization metadata = %v, want none", *gotAuth)
	}
}

type stubTokenSource struct {
	token string
	err   error
	calls int
}

func (s *stubTokenSource) Token(ctx context.Context) (string, error) {
	s.calls++
	return s.token, s.err
}

func TestNewClient_WithTokenSource_AttachesResolvedTokenPerCall(t *testing.T) {
	// Arrange
	dialer, gotAuth := newBufconnServer(t)
	ctx := context.Background()
	ts := &stubTokenSource{token: "resolved-token"}

	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithTokenSource(ts),
		withDialOptions(grpc.WithContextDialer(dialer)),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	_, err = healthpb.NewHealthClient(client.Conn()).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []string{"Bearer resolved-token"}
	if len(*gotAuth) != 1 || (*gotAuth)[0] != want[0] {
		t.Errorf("server saw authorization metadata = %v, want %v", *gotAuth, want)
	}
	if ts.calls != 1 {
		t.Errorf("TokenSource.Token called %d times, want 1 (resolved fresh per call)", ts.calls)
	}
}

func TestNewClient_WithTokenSource_ResolutionFailureMapsToUnauthenticated(t *testing.T) {
	// Arrange
	dialer, _ := newBufconnServer(t)
	ctx := context.Background()
	ts := &stubTokenSource{err: errors.New("refresh token expired")}

	client, err := NewClient(ctx,
		WithEndpoint("passthrough:///bufnet"),
		WithTokenSource(ts),
		withDialOptions(grpc.WithContextDialer(dialer)),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	// Act
	_, err = healthpb.NewHealthClient(client.Conn()).Check(ctx, &healthpb.HealthCheckRequest{})

	// Assert
	if err == nil {
		t.Fatal("Check() with a failing TokenSource: want error, got nil")
	}
	if code := status.Code(err); code != codes.Unauthenticated {
		t.Errorf("status.Code(err) = %v, want %v", code, codes.Unauthenticated)
	}
}

type stubIamAdminServer struct {
	iamv1.UnimplementedIamAdminServiceServer
}

func (stubIamAdminServer) GetCurrentUser(context.Context, *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
	return &iamv1.User{UserId: "u1"}, nil
}

func TestNewClient_WiresIAMFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	iamv1.RegisterIamAdminServiceServer(srv, stubIamAdminServer{})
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
	got, err := client.IAM.GetCurrentUser(ctx)

	// Assert
	if err != nil {
		t.Fatalf("client.IAM.GetCurrentUser: %v", err)
	}
	if got.UserId != "u1" {
		t.Errorf("GetCurrentUser().Id = %q, want %q", got.UserId, "u1")
	}
}

type stubProjectServer struct {
	projectv1.UnimplementedProjectServiceServer
}

func (stubProjectServer) GetProject(context.Context, *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	return &projectv1.Project{ProjectId: "p1"}, nil
}

func TestNewClient_WiresProjectFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	projectv1.RegisterProjectServiceServer(srv, stubProjectServer{})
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
	got, err := client.Project.GetProject(ctx, "p1")

	// Assert
	if err != nil {
		t.Fatalf("client.Project.GetProject: %v", err)
	}
	if got.ProjectId != "p1" {
		t.Errorf("GetProject().Id = %q, want %q", got.ProjectId, "p1")
	}
}

type stubStorageServer struct {
	storagev1.UnimplementedStorageServiceServer
}

func (stubStorageServer) GetBucket(_ context.Context, req *storagev1.GetBucketRequest) (*storagev1.Bucket, error) {
	return &storagev1.Bucket{ProjectId: req.ProjectId, Name: req.BucketName}, nil
}

func TestNewClient_WiresStorageFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	storagev1.RegisterStorageServiceServer(srv, stubStorageServer{})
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
	got, err := client.Storage.GetBucket(ctx, "p1", "assets")

	// Assert
	if err != nil {
		t.Fatalf("client.Storage.GetBucket: %v", err)
	}
	if got.Name != "assets" {
		t.Errorf("GetBucket().Name = %q, want %q", got.Name, "assets")
	}
}

type stubDatabaseServer struct {
	databasev1.UnimplementedDatabaseServiceServer
}

func (stubDatabaseServer) GetDatabase(_ context.Context, r *databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
	return &databasev1.Database{DatabaseId: r.DatabaseId}, nil
}

func TestNewClient_WiresDatabaseFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	databasev1.RegisterDatabaseServiceServer(srv, stubDatabaseServer{})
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
	got, err := client.Database.GetDatabase(ctx, "p1", "e1", "db-1")

	// Assert
	if err != nil {
		t.Fatalf("client.Database.GetDatabase: %v", err)
	}
	if got.DatabaseId != "db-1" {
		t.Errorf("GetDatabase().DatabaseId = %q, want %q", got.DatabaseId, "db-1")
	}
}

type stubAuditServer struct {
	auditv1.UnimplementedAuditServiceServer
}

func (stubAuditServer) GetRetentionPolicy(context.Context, *auditv1.GetRetentionPolicyRequest) (*auditv1.RetentionPolicy, error) {
	return &auditv1.RetentionPolicy{ProjectId: "p1"}, nil
}

func TestNewClient_WiresAuditFieldOverTheSameConnection(t *testing.T) {
	// Arrange
	lis := bufconn.Listen(1024 * 1024)
	srv := grpc.NewServer()
	auditv1.RegisterAuditServiceServer(srv, stubAuditServer{})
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
	got, err := client.Audit.GetRetentionPolicy(ctx, "p1")

	// Assert
	if err != nil {
		t.Fatalf("client.Audit.GetRetentionPolicy: %v", err)
	}
	if got.ProjectId != "p1" {
		t.Errorf("GetRetentionPolicy().ProjectId = %q, want %q", got.ProjectId, "p1")
	}
}

func TestNewClient_RequiresEndpoint(t *testing.T) {
	// Act
	_, err := NewClient(context.Background())

	// Assert
	if err == nil {
		t.Fatal("NewClient() with no endpoint and no dial options: want error, got nil")
	}
}
