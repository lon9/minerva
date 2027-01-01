package application_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/sdk/go/application"
)

type mockGitHubAppServer struct {
	applicationv1.UnimplementedGitHubAppServiceServer

	gotProject      string
	gotInstallation int64
	gotComplete     *applicationv1.CompleteGitHubInstallationRequest
}

func (m *mockGitHubAppServer) GetGitHubInstallUrl(_ context.Context, r *applicationv1.GetGitHubInstallUrlRequest) (*applicationv1.GetGitHubInstallUrlResponse, error) {
	m.gotProject = r.ProjectId
	return &applicationv1.GetGitHubInstallUrlResponse{InstallUrl: "https://github.com/apps/x/installations/new?state=s"}, nil
}

func (m *mockGitHubAppServer) CompleteGitHubInstallation(_ context.Context, r *applicationv1.CompleteGitHubInstallationRequest) (*applicationv1.GitHubInstallation, error) {
	m.gotComplete = r
	return &applicationv1.GitHubInstallation{GithubInstallationId: r.GithubInstallationId, ProjectId: r.ProjectId, AccountLogin: "acme"}, nil
}

func (m *mockGitHubAppServer) ListGitHubInstallations(_ context.Context, r *applicationv1.ListGitHubInstallationsRequest) (*applicationv1.ListGitHubInstallationsResponse, error) {
	m.gotProject = r.ProjectId
	return &applicationv1.ListGitHubInstallationsResponse{Installations: []*applicationv1.GitHubInstallation{{GithubInstallationId: 7}}}, nil
}

func (m *mockGitHubAppServer) DeleteGitHubInstallation(_ context.Context, r *applicationv1.DeleteGitHubInstallationRequest) (*applicationv1.DeleteGitHubInstallationResponse, error) {
	m.gotProject, m.gotInstallation = r.ProjectId, r.GithubInstallationId
	return &applicationv1.DeleteGitHubInstallationResponse{}, nil
}

func (m *mockGitHubAppServer) ListGitHubRepositories(_ context.Context, r *applicationv1.ListGitHubRepositoriesRequest) (*applicationv1.ListGitHubRepositoriesResponse, error) {
	m.gotProject, m.gotInstallation = r.ProjectId, r.GithubInstallationId
	return &applicationv1.ListGitHubRepositoriesResponse{Repositories: []*applicationv1.GitHubRepository{{RepositoryId: 99, FullName: "acme/web", Private: true}}}, nil
}

func newGitHubAppTestClient(t *testing.T, srv applicationv1.GitHubAppServiceServer) *application.Client {
	t.Helper()
	lis := bufconn.Listen(1024 * 1024)
	grpcSrv := grpc.NewServer()
	applicationv1.RegisterGitHubAppServiceServer(grpcSrv, srv)
	go func() { _ = grpcSrv.Serve(lis) }()
	t.Cleanup(grpcSrv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return application.NewClient(conn)
}

func TestGitHubApp_ClientForwardsEachCallToTheService(t *testing.T) {
	// Arrange
	srv := &mockGitHubAppServer{}
	c := newGitHubAppTestClient(t, srv)
	ctx := context.Background()

	// Act / Assert
	url, err := c.GetGitHubInstallURL(ctx, "proj-1")
	if err != nil || url == "" || srv.gotProject != "proj-1" {
		t.Fatalf("GetGitHubInstallURL = %q, %v (project %q)", url, err, srv.gotProject)
	}

	gi, err := c.CompleteGitHubInstallation(ctx, &applicationv1.CompleteGitHubInstallationRequest{ProjectId: "proj-1", GithubInstallationId: 7, Code: "c", State: "s"})
	if err != nil || gi.AccountLogin != "acme" || srv.gotComplete.Code != "c" || srv.gotComplete.State != "s" {
		t.Fatalf("CompleteGitHubInstallation = %+v, %v", gi, err)
	}

	list, err := c.ListGitHubInstallations(ctx, "proj-1")
	if err != nil || len(list) != 1 || list[0].GithubInstallationId != 7 {
		t.Fatalf("ListGitHubInstallations = %+v, %v", list, err)
	}

	repos, err := c.ListGitHubRepositories(ctx, "proj-1", 7)
	if err != nil || len(repos) != 1 || repos[0].FullName != "acme/web" || srv.gotInstallation != 7 {
		t.Fatalf("ListGitHubRepositories = %+v, %v", repos, err)
	}

	srv.gotInstallation = 0
	if err := c.DeleteGitHubInstallation(ctx, "proj-1", 7); err != nil || srv.gotInstallation != 7 {
		t.Fatalf("DeleteGitHubInstallation: %v (installation %d)", err, srv.gotInstallation)
	}
}
