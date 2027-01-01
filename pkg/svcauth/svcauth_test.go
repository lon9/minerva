package svcauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/svcauth"
)

// startTokenServer serves a Hydra-shaped client_credentials endpoint and
// records the form of the last request it received.
func startTokenServer(t *testing.T) (tokenURL string, lastForm func() map[string][]string) {
	t.Helper()
	var form map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = map[string][]string(r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-1", "token_type": "Bearer", "expires_in": 3600})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() map[string][]string { return form }
}

func TestCredentials_AttachesBearerTokenAndRequestsTheGivenAudience(t *testing.T) {
	tokenURL, lastForm := startTokenServer(t)

	creds := svcauth.Credentials(context.Background(), tokenURL, "client-id", "client-secret", "minerva-gateway")
	md, err := creds.GetRequestMetadata(context.Background())

	if err != nil {
		t.Fatalf("GetRequestMetadata: %v", err)
	}
	if got := md["authorization"]; got != "Bearer tok-1" {
		t.Fatalf("authorization = %q, want %q", got, "Bearer tok-1")
	}
	if got := lastForm()["audience"]; len(got) != 1 || got[0] != "minerva-gateway" {
		t.Fatalf("audience form field = %v, want [minerva-gateway]", got)
	}
}

func TestCredentials_TwoCallsRequestTheirOwnAudienceIndependently(t *testing.T) {
	tokenURL, lastForm := startTokenServer(t)

	first := svcauth.Credentials(context.Background(), tokenURL, "a", "b", "audience-one")
	if _, err := first.GetRequestMetadata(context.Background()); err != nil {
		t.Fatalf("first GetRequestMetadata: %v", err)
	}
	if got := lastForm()["audience"]; len(got) != 1 || got[0] != "audience-one" {
		t.Fatalf("first call's audience = %v, want [audience-one]", got)
	}

	second := svcauth.Credentials(context.Background(), tokenURL, "a", "b", "audience-two")
	if _, err := second.GetRequestMetadata(context.Background()); err != nil {
		t.Fatalf("second GetRequestMetadata: %v", err)
	}
	if got := lastForm()["audience"]; len(got) != 1 || got[0] != "audience-two" {
		t.Fatalf("second call's audience = %v, want [audience-two] (must not still carry the first call's audience)", got)
	}
}

func TestCredentials_PropagatesTokenEndpointErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	creds := svcauth.Credentials(context.Background(), srv.URL, "client-id", "client-secret", "minerva-gateway")
	if _, err := creds.GetRequestMetadata(context.Background()); err == nil {
		t.Fatal("GetRequestMetadata() error = nil, want an error from the failing token endpoint")
	}
}

func TestCredentials_RequireTransportSecurityIsFalse(t *testing.T) {
	creds := svcauth.Credentials(context.Background(), "http://unused", "id", "secret", "aud")
	if creds.RequireTransportSecurity() {
		t.Error("RequireTransportSecurity() = true, want false (this repo's internal gRPC is plaintext h2c, ADR-0002)")
	}
}

func TestDial_ReturnsAUsableConnectionWithoutBlocking(t *testing.T) {
	// grpc.NewClient (unlike the deprecated grpc.Dial) never blocks or dials
	// eagerly, so an unreachable endpoint/token URL still returns a
	// connection - only a real RPC over it would fail. This guards Dial's
	// wiring (transport credentials + PerRPCCredentials + stats handler)
	// rather than any live network behavior.
	conn, err := svcauth.Dial(context.Background(), "127.0.0.1:0", "http://unused/oauth2/token", "id", "secret", "aud")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()
	if conn == nil {
		t.Fatal("Dial returned a nil connection with no error")
	}
}

// fakeClient wraps the grpc.ClientConnInterface DialClient's newClient
// receives, standing in for a generated *v1connect/*v1.NewXServiceClient
// constructor without pulling a proto package into this test.
type fakeClient struct {
	conn grpc.ClientConnInterface
}

func TestDialClient_CallsNewClientWithAUsableConnection(t *testing.T) {
	// cmd/iam-admin, cmd/project-admin, and cmd/notification-worker each
	// used to hand-roll "svcauth.Dial then wrap the *grpc.ClientConn in a
	// generated client constructor" for every generated service client they
	// dial; DialClient is that pattern in one place.
	client, err := svcauth.DialClient(context.Background(), "127.0.0.1:0", "http://unused/oauth2/token", "id", "secret", "aud",
		func(cc grpc.ClientConnInterface) fakeClient { return fakeClient{conn: cc} })
	if err != nil {
		t.Fatalf("DialClient: %v", err)
	}
	if client.conn == nil {
		t.Fatal("DialClient: newClient was called with a nil connection")
	}
}

// Hydra registers client_credentials clients with client_secret_basic. With
// oauth2's auto-detected auth style a failing token endpoint (a token hook
// outage, say) is retried with client_secret_post, and Hydra's resulting
// invalid_client hides the real failure.
func TestCredentials_SendsSecretInBasicHeaderAndDoesNotRetryAsPost(t *testing.T) {
	var requests int
	var sawBasic bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _, sawBasic = r.BasicAuth()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"server_error","error_description":"token hook failed"}`))
	}))
	t.Cleanup(srv.Close)

	creds := svcauth.Credentials(context.Background(), srv.URL, "client-id", "client-secret", "minerva-gateway")
	_, err := creds.GetRequestMetadata(context.Background())

	if err == nil || !strings.Contains(err.Error(), "token hook failed") {
		t.Fatalf("err = %v, want the token endpoint's own error", err)
	}
	if requests != 1 || !sawBasic {
		t.Fatalf("requests = %d, basic auth = %v; want exactly one request using the Authorization header", requests, sawBasic)
	}
}

func TestDefaultDeadline_AddsADeadlineWhenTheCallerSetNone(t *testing.T) {
	// Arrange
	var got time.Duration
	invoker := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		d, ok := ctx.Deadline()
		if !ok {
			t.Fatal("no deadline reached the invoker")
		}
		got = time.Until(d)
		return nil
	}

	// Act
	err := svcauth.DefaultDeadline(time.Minute)(context.Background(), "/m", nil, nil, nil, invoker)

	// Assert
	if err != nil {
		t.Fatalf("interceptor: %v", err)
	}
	if got <= 0 || got > time.Minute {
		t.Fatalf("deadline in %v, want within (0, 1m]", got)
	}
}

func TestDefaultDeadline_KeepsTheCallersOwnDeadline(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	want, _ := ctx.Deadline()
	invoker := func(ctx context.Context, _ string, _, _ any, _ *grpc.ClientConn, _ ...grpc.CallOption) error {
		if got, _ := ctx.Deadline(); !got.Equal(want) {
			t.Fatalf("deadline = %v, want the caller's %v", got, want)
		}
		return nil
	}

	// Act
	err := svcauth.DefaultDeadline(time.Second)(ctx, "/m", nil, nil, nil, invoker)

	// Assert
	if err != nil {
		t.Fatalf("interceptor: %v", err)
	}
}
