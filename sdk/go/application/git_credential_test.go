package application_test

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

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

type mockGitCredentialServer struct {
	applicationv1.UnimplementedGitCredentialServiceServer
	create func(context.Context, *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error)
	get    func(context.Context, *applicationv1.GetGitCredentialRequest) (*applicationv1.GitCredential, error)
	list   func(context.Context, *applicationv1.ListGitCredentialsRequest) (*applicationv1.ListGitCredentialsResponse, error)
	del    func(context.Context, *applicationv1.DeleteGitCredentialRequest) (*applicationv1.DeleteGitCredentialResponse, error)
}

func (m *mockGitCredentialServer) CreateGitCredential(ctx context.Context, r *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error) {
	return m.create(ctx, r)
}
func (m *mockGitCredentialServer) GetGitCredential(ctx context.Context, r *applicationv1.GetGitCredentialRequest) (*applicationv1.GitCredential, error) {
	return m.get(ctx, r)
}
func (m *mockGitCredentialServer) ListGitCredentials(ctx context.Context, r *applicationv1.ListGitCredentialsRequest) (*applicationv1.ListGitCredentialsResponse, error) {
	return m.list(ctx, r)
}
func (m *mockGitCredentialServer) DeleteGitCredential(ctx context.Context, r *applicationv1.DeleteGitCredentialRequest) (*applicationv1.DeleteGitCredentialResponse, error) {
	return m.del(ctx, r)
}

func newGitCredentialTestClient(t *testing.T, srv applicationv1.GitCredentialServiceServer, opts ...application.Option) *application.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	applicationv1.RegisterGitCredentialServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return application.NewClient(conn, opts...)
}

func TestCreateGitCredential_SendsRequestAndRetriesUnavailable(t *testing.T) {
	// Arrange: the Namespace is not ready on the first attempt
	calls := 0
	var got *applicationv1.CreateGitCredentialRequest
	client := newGitCredentialTestClient(t, &mockGitCredentialServer{create: func(_ context.Context, r *applicationv1.CreateGitCredentialRequest) (*applicationv1.GitCredential, error) {
		calls++
		got = r
		if calls == 1 {
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		}
		return &applicationv1.GitCredential{GitCredentialId: "gcr-1"}, nil
	}}, application.WithCreateRetry(3, time.Millisecond))

	// Act
	gc, err := client.CreateGitCredential(context.Background(), &applicationv1.CreateGitCredentialRequest{
		ProjectId: "p-1", EnvironmentId: "env-1", DisplayName: "pat", Host: "github.com",
		Secret: &applicationv1.GitCredentialSecret{Token: "t"},
	})

	// Assert
	if err != nil {
		t.Fatalf("CreateGitCredential: %v", err)
	}
	if gc.GitCredentialId != "gcr-1" || calls != 2 || got.Secret.Token != "t" || got.ProjectId != "p-1" {
		t.Errorf("gc = %+v, calls = %d, req = %+v", gc, calls, got)
	}
}

func TestGetListDeleteGitCredential_SendTheirIdentifiersAndListPages(t *testing.T) {
	// Arrange
	var gotGet *applicationv1.GetGitCredentialRequest
	var gotDelete *applicationv1.DeleteGitCredentialRequest
	var tokens []string
	client := newGitCredentialTestClient(t, &mockGitCredentialServer{
		get: func(_ context.Context, r *applicationv1.GetGitCredentialRequest) (*applicationv1.GitCredential, error) {
			gotGet = r
			return &applicationv1.GitCredential{GitCredentialId: r.GitCredentialId}, nil
		},
		list: func(_ context.Context, r *applicationv1.ListGitCredentialsRequest) (*applicationv1.ListGitCredentialsResponse, error) {
			tokens = append(tokens, r.PageToken)
			if r.PageToken == "" {
				return &applicationv1.ListGitCredentialsResponse{GitCredentials: []*applicationv1.GitCredential{{GitCredentialId: "gcr-1"}}, NextPageToken: "next"}, nil
			}
			return &applicationv1.ListGitCredentialsResponse{GitCredentials: []*applicationv1.GitCredential{{GitCredentialId: "gcr-2"}}}, nil
		},
		del: func(_ context.Context, r *applicationv1.DeleteGitCredentialRequest) (*applicationv1.DeleteGitCredentialResponse, error) {
			gotDelete = r
			return &applicationv1.DeleteGitCredentialResponse{}, nil
		},
	})

	// Act
	gc, getErr := client.GetGitCredential(context.Background(), "p-1", "env-1", "gcr-1")
	var ids []string
	for item, err := range client.ListGitCredentials(context.Background(), "p-1", "env-1") {
		if err != nil {
			t.Fatalf("ListGitCredentials: %v", err)
		}
		ids = append(ids, item.GitCredentialId)
	}
	delErr := client.DeleteGitCredential(context.Background(), "p-1", "env-1", "gcr-1")

	// Assert
	if getErr != nil || gc.GitCredentialId != "gcr-1" || gotGet.ProjectId != "p-1" || gotGet.EnvironmentId != "env-1" {
		t.Errorf("get: gc = %+v, err = %v, req = %+v", gc, getErr, gotGet)
	}
	if len(ids) != 2 || ids[0] != "gcr-1" || ids[1] != "gcr-2" || len(tokens) != 2 || tokens[1] != "next" {
		t.Errorf("list ids = %v, tokens = %v", ids, tokens)
	}
	if delErr != nil || gotDelete.GitCredentialId != "gcr-1" || gotDelete.EnvironmentId != "env-1" {
		t.Errorf("delete: err = %v, req = %+v", delErr, gotDelete)
	}
}
