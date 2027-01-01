package forwardauth_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

const readProcedure = "/paas.project.v1.ProjectService/GetProject"

// fakeLimiter answers every call the same way and records who was counted.
type fakeLimiter struct {
	retryAfter time.Duration
	err        error
	counted    []string
}

func (f *fakeLimiter) Allow(_ context.Context, principalID, clientID string) (time.Duration, error) {
	f.counted = append(f.counted, principalID+"/"+clientID)
	return f.retryAfter, f.err
}

func mcpRequest(t *testing.T, contentType string, mutate func(*jwt.MapClaims)) (*forwardauth.Verifier, *http.Request) {
	t.Helper()
	key := mustGenerateRSAKey(t)
	token := signedToken(t, jwt.SigningMethodRS256, key, mutate)
	req := httptest.NewRequest(http.MethodGet, "/forwardauth", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Forwarded-Uri", readProcedure)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return newTestVerifier(&key.PublicKey).AcceptingMCP(), req
}

func mcpClaims(c *jwt.MapClaims) {
	(*c)["aud"] = []string{"minerva-mcp"}
	(*c)["scp"] = []string{"mcp:read"}
	(*c)["client_id"] = "agent-client"
}

func TestHandler_ServeHTTP_countsMCPCallsPerUserAndClient(t *testing.T) {
	limiter := &fakeLimiter{}
	verifier, req := mcpRequest(t, "application/json", mcpClaims)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter}).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(limiter.counted) != 1 || limiter.counted[0] != "user-123/agent-client" {
		t.Errorf("counted = %v, want [user-123/agent-client]", limiter.counted)
	}
}

func TestHandler_ServeHTTP_doesNotCountGatewayTokens(t *testing.T) {
	limiter := &fakeLimiter{retryAfter: time.Minute}
	verifier, req := mcpRequest(t, "application/json", nil)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter}).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || len(limiter.counted) != 0 {
		t.Errorf("status = %d, counted = %v; want 200 and nothing counted", rec.Code, limiter.counted)
	}
}

func TestHandler_ServeHTTP_doesNotCountRefusedCalls(t *testing.T) {
	limiter := &fakeLimiter{}
	verifier, req := mcpRequest(t, "application/json", mcpClaims)
	req.Header.Set("X-Forwarded-Uri", "/paas.project.v1.ProjectService/CreateEnvironment")
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter}).ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden || len(limiter.counted) != 0 {
		t.Errorf("status = %d, counted = %v; want 403 and nothing counted", rec.Code, limiter.counted)
	}
}

func TestHandler_ServeHTTP_refusesAnMCPCallOverTheLimit(t *testing.T) {
	limiter := &fakeLimiter{retryAfter: 1500 * time.Millisecond}
	verifier, req := mcpRequest(t, "application/json", mcpClaims)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter}).ServeHTTP(rec, req)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2 (rounded up)", got)
	}
	if rec.Header().Get(forwardauth.HeaderPrincipalID) != "" {
		t.Error("a refused request still carries the principal header")
	}
	var body struct{ Code, Message string }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if body.Code != "resource_exhausted" || !strings.Contains(body.Message, "Wait 2 seconds") {
		t.Errorf("body = %+v", body)
	}
}

func TestHandler_ServeHTTP_allowsMCPCallsWhenTheLimiterFails(t *testing.T) {
	limiter := &fakeLimiter{err: errors.New("valkey is down")}
	verifier, req := mcpRequest(t, "application/json", mcpClaims)
	rec := httptest.NewRecorder()

	(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter}).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

// The MCP adapter calls the gateway with gRPC, and Traefik hands ForwardAuth's
// response to it unchanged. A real gRPC client must read the code and the
// message from it, not just the HTTP status.
func TestHandler_ServeHTTP_refusalIsReadableByAGRPCClient(t *testing.T) {
	cases := []struct {
		name      string
		procedure string
		limiter   *fakeLimiter
		want      codes.Code
		message   string
	}{
		{"over the limit", readProcedure, &fakeLimiter{retryAfter: 30 * time.Second}, codes.ResourceExhausted, "Wait 30 seconds"},
		{"outside the scope", "/paas.project.v1.ProjectService/CreateEnvironment", &fakeLimiter{}, codes.PermissionDenied, "only MCP tools"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := mustGenerateRSAKey(t)
			handler := &forwardauth.Handler{Verifier: newTestVerifier(&key.PublicKey).AcceptingMCP(), MCPLimiter: tc.limiter}
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.Header.Set("X-Forwarded-Uri", r.URL.Path)
				handler.ServeHTTP(w, r)
			}))
			server.EnableHTTP2 = true
			server.StartTLS()
			t.Cleanup(server.Close)
			conn, err := grpc.NewClient(server.Listener.Addr().String(),
				grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{InsecureSkipVerify: true}))) // test server certificate
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			token := signedToken(t, jwt.SigningMethodRS256, key, mcpClaims)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			err = conn.Invoke(ctx, tc.procedure, &emptypb.Empty{}, &emptypb.Empty{},
				grpc.PerRPCCredentials(bearer(token)))

			st := status.Convert(err)
			if st.Code() != tc.want || !strings.Contains(st.Message(), tc.message) {
				t.Errorf("status = %s %q, want %s containing %q", st.Code(), st.Message(), tc.want, tc.message)
			}
		})
	}
}

// bearer sends a token as per-RPC credentials.
type bearer string

func (b bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + string(b)}, nil
}

func (bearer) RequireTransportSecurity() bool { return true }
