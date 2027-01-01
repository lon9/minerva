package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

type replicaBackend struct {
	projectv1.UnimplementedProjectServiceServer

	mu      sync.Mutex
	tokens  map[string][]string // project id to the authorization headers it was read with
	deletes []string

	// Set only by a test that wants GetProject to block until cancelled.
	started, cancelled chan struct{}
	unblock            chan struct{}
}

func (b *replicaBackend) release() { close(b.unblock) }

func (b *replicaBackend) GetProject(ctx context.Context, req *projectv1.GetProjectRequest) (*projectv1.Project, error) {
	if b.started != nil {
		close(b.started)
		select {
		case <-ctx.Done():
			close(b.cancelled)
		case <-b.unblock:
		}
		return &projectv1.Project{}, nil
	}
	md, _ := metadata.FromIncomingContext(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.tokens[req.GetProjectId()] = append(b.tokens[req.GetProjectId()], md.Get("authorization")...)
	return &projectv1.Project{}, nil
}

func (b *replicaBackend) DeleteProject(_ context.Context, req *projectv1.DeleteProjectRequest) (*projectv1.DeleteProjectResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.deletes = append(b.deletes, req.GetProjectId())
	return &projectv1.DeleteProjectResponse{}, nil
}

func (b *replicaBackend) deleted() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.deletes)
}

// startReplicas serves two independently built muxes behind one URL, sending
// each request to the other one than the last, as a Service without sticky
// routing may.
func startReplicas(t *testing.T) (*replicaBackend, *rsa.PrivateKey, string) {
	t.Helper()
	backend := &replicaBackend{tokens: map[string][]string{}, unblock: make(chan struct{})}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	grpcServer := grpc.NewServer()
	projectv1.RegisterProjectServiceServer(grpcServer, backend)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(grpcServer.Stop)

	key := mustGenerateRSAKey(t)
	cfg := config{ControlPlaneEndpoint: lis.Addr().String(), PlatformAdminEndpoint: lis.Addr().String(), JWTIssuer: testIssuer}
	replica := func() http.Handler {
		return mustMux(t, cfg, testVerifier(t, &key.PublicKey), "http://mcp.test/", protomcp.AudienceTenant)
	}
	replicas := []http.Handler{replica(), replica()}
	var requests atomic.Uint64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		replicas[requests.Add(1)%2].ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return backend, key, srv.URL
}

func signUserToken(t *testing.T, key *rsa.PrivateKey, principalID string, scopes ...string) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": testIssuer,
		"aud": testAudience,
		"scp": scopes,
		"exp": time.Now().Add(5 * time.Minute).Unix(),
		"ext": map[string]any{"principal_type": "user", "principal_id": principalID},
	}).SignedString(key)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}
	return signed
}

func connectReplicas(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.1"}, &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirmation": "p1"}}, nil
		},
	})
	cs, err := client.Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: url, HTTPClient: &http.Client{Transport: bearerRoundTripper{&token}}}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	var names []string
	for tool, err := range cs.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatalf("tools/list: %v", err)
		}
		names = append(names, tool.Name)
	}
	return names
}

func TestReplicas_serveOneClientsConfirmedDeleteOnCurrentProtocol(t *testing.T) {
	// Arrange
	backend, key, url := startReplicas(t)
	cs := connectReplicas(t, url, signUserToken(t, key, "user-1", "mcp:read", "mcp:write"))

	// Act
	names := toolNames(t, cs)
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "project_delete_project", Arguments: map[string]any{"project_id": "p1"}})

	// Assert
	if got := cs.InitializeResult().ProtocolVersion; got != "2026-07-28" {
		t.Errorf("negotiated %s, want 2026-07-28", got)
	}
	if !slices.Contains(names, "project_delete_project") {
		t.Error("the destructive tool is not listed to a client that declares elicitation")
	}
	if err != nil || res.IsError {
		t.Fatalf("CallTool: err=%v result=%+v", err, res)
	}
	if got := backend.deleted(); !slices.Equal(got, []string{"p1"}) {
		t.Errorf("deletes = %v, want exactly one of p1", got)
	}
}

// postLegacy sends one request as a client of a protocol before 2026-07-28 does
// and returns the status and body.
func postLegacy(t *testing.T, url, token, body string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if !strings.Contains(body, `"method":"initialize"`) {
		req.Header.Set("Mcp-Protocol-Version", "2025-06-18")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return res.StatusCode, string(got)
}

// A stateless server keeps no capabilities of an older client, so it cannot ask
// it to confirm: destructive tools are hidden and refused.
func TestReplicas_offerOlderProtocolClientsNoDestructiveTool(t *testing.T) {
	// Arrange
	backend, key, url := startReplicas(t)
	token := signUserToken(t, key, "user-1", "mcp:read", "mcp:write")

	// Act
	initStatus, initBody := postLegacy(t, url, token, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{"elicitation":{}},"clientInfo":{"name":"old","version":"1"}}}`)
	listStatus, list := postLegacy(t, url, token, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	_, deleted := postLegacy(t, url, token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"project_delete_project","arguments":{"project_id":"p1"}}}`)

	// Assert
	if initStatus != http.StatusOK || !strings.Contains(initBody, `"protocolVersion":"2025-06-18"`) {
		t.Errorf("initialize = %d %s", initStatus, initBody)
	}
	if listStatus != http.StatusOK || !strings.Contains(list, `"project_get_project"`) {
		t.Fatalf("tools/list = %d %.200s", listStatus, list)
	}
	if strings.Contains(list, `"project_delete_project"`) {
		t.Error("an older client is offered a tool it cannot confirm")
	}
	if !strings.Contains(deleted, `"error"`) && !strings.Contains(deleted, `"isError":true`) {
		t.Errorf("delete = %s, want an error", deleted)
	}
	if got := backend.deleted(); len(got) != 0 {
		t.Errorf("deletes = %v, want none", got)
	}
	// Hiding the tools from one client must not take them from the shared server.
	if names := toolNames(t, connectReplicas(t, url, token)); !slices.Contains(names, "project_delete_project") {
		t.Error("a current client lost the destructive tool after an older one listed")
	}
}

func TestReplicas_forwardEachCallersOwnTokenOverSharedConnections(t *testing.T) {
	// Arrange
	backend, key, url := startReplicas(t)
	tokens := map[string]string{}
	sessions := map[string]*mcp.ClientSession{}
	for _, user := range []string{"alice", "bob"} {
		tokens[user] = signUserToken(t, key, user, "mcp:read")
		sessions[user] = connectReplicas(t, url, tokens[user])
	}

	// Act
	var wg sync.WaitGroup
	for user, cs := range sessions {
		for range 10 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "project_get_project", Arguments: map[string]any{"project_id": user}})
				if err != nil || res.IsError {
					t.Errorf("%s: err=%v result=%+v", user, err, res)
				}
			}()
		}
	}
	wg.Wait()

	// Assert
	for user, token := range tokens {
		if got := backend.tokens[user]; len(got) != 10 || slices.ContainsFunc(got, func(h string) bool { return h != "Bearer "+token }) {
			t.Errorf("%s: %d reads, not all with their own token", user, len(got))
		}
	}
}

// The servers are built once for both scopes; a read-only token must still get
// only the read-only one.
func TestReplicas_keepReadOnlyTokensOffWriteTools(t *testing.T) {
	// Arrange
	backend, key, url := startReplicas(t)
	_ = toolNames(t, connectReplicas(t, url, signUserToken(t, key, "writer", "mcp:read", "mcp:write")))
	reader := connectReplicas(t, url, signUserToken(t, key, "reader", "mcp:read"))

	// Act
	names := toolNames(t, reader)
	res, err := reader.CallTool(t.Context(), &mcp.CallToolParams{Name: "project_delete_project", Arguments: map[string]any{"project_id": "p1"}})

	// Assert
	if slices.Contains(names, "project_delete_project") || !slices.Contains(names, "project_get_project") {
		t.Error("a read-only token must be listed the read-only tools only")
	}
	if err == nil && !res.IsError {
		t.Error("a read-only token called a write tool")
	}
	if got := backend.deleted(); len(got) != 0 {
		t.Errorf("deletes = %v, want none", got)
	}
}

// Nothing else stops a call whose client went away: a stateless server has no
// session to take a cancellation notice to.
func TestReplicas_stopTheRPCOfACancelledCall(t *testing.T) {
	// Arrange
	backend, key, url := startReplicas(t)
	backend.started, backend.cancelled = make(chan struct{}), make(chan struct{})
	cs := connectReplicas(t, url, signUserToken(t, key, "user-1", "mcp:read"))
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	// Act
	go func() {
		defer close(done)
		_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "project_get_project", Arguments: map[string]any{"project_id": "p1"}})
	}()
	select {
	case <-backend.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the RPC never started")
	}
	cancel()

	// Assert: well before the 30 s default deadline of a unary call.
	select {
	case <-backend.cancelled:
	case <-time.After(5 * time.Second):
		t.Error("the RPC still runs after its caller cancelled")
		backend.release()
	}
	<-done
}
