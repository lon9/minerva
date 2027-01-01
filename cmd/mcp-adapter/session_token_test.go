package main

import (
	"context"
	"crypto/rsa"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// recordingProjectServer records the authorization metadata of every GetProject.
type recordingProjectServer struct {
	projectv1.UnimplementedProjectServiceServer

	mu   sync.Mutex
	seen []string
}

func (s *recordingProjectServer) GetProject(ctx context.Context, _ *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seen = append(s.seen, md.Get("authorization")...)
	return &projectv1.Project{}, nil
}

type bearerRoundTripper struct{ token *string }

func (rt bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+*rt.token)
	return http.DefaultTransport.RoundTrip(r)
}

func signTestTokenExpiring(t *testing.T, key *rsa.PrivateKey, principalID string, ttl time.Duration) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"scp": []string{"mcp:read"},
		"exp": time.Now().Add(ttl).Unix(),
		"ext": map[string]any{"principal_type": "user", "principal_id": principalID},
	}).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

// A session outlives an access token (10 minutes): a client that refreshes its
// token mid-session must have the new one forwarded to the Control Plane.
func TestNewMux_forwardsTheTokenOfEachRequestNotOfTheSessionStart(t *testing.T) {
	// Arrange
	backend := &recordingProjectServer{}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcServer := grpc.NewServer()
	projectv1.RegisterProjectServiceServer(grpcServer, backend)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	key := mustGenerateRSAKey(t)
	srv := httptest.NewServer(mustMux(t, config{ControlPlaneEndpoint: lis.Addr().String(), JWTIssuer: testIssuer},
		testVerifier(t, &key.PublicKey), "http://mcp.test/", protomcp.AudienceTenant))
	t.Cleanup(srv.Close)

	first := signTestTokenExpiring(t, key, "user-123", 5*time.Minute)
	refreshed := signTestTokenExpiring(t, key, "user-123", 10*time.Minute)
	current := first
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: bearerRoundTripper{&current}}}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	getProject := func() {
		t.Helper()
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "project_get_project", Arguments: map[string]any{"projectId": "p"}})
		if err != nil || res.IsError {
			t.Fatalf("CallTool: err=%v result=%+v", err, res)
		}
	}

	// Act
	getProject()
	current = refreshed
	getProject()

	// Assert
	want := []string{"Bearer " + first, "Bearer " + refreshed}
	if len(backend.seen) != 2 || backend.seen[0] != want[0] || backend.seen[1] != want[1] {
		t.Errorf("backend saw %d tokens, second is refreshed=%v", len(backend.seen), len(backend.seen) == 2 && backend.seen[1] == want[1])
	}
}
