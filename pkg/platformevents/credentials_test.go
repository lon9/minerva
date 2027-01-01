package platformevents

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// startTokenServer serves a Hydra-shaped client_credentials endpoint and
// records the form of the last request it received.
func startTokenServer(t *testing.T) (url string, lastForm func() map[string][]string) {
	t.Helper()
	var form map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		form = map[string][]string(r.PostForm)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-1", "token_type": "bearer", "expires_in": 3600})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() map[string][]string { return form }
}

func TestNewIngestCredentialsRequestsTheIngestAudience(t *testing.T) {
	tokenURL, lastForm := startTokenServer(t)
	creds := NewIngestCredentials(context.Background(), tokenURL, "client-id", "client-secret")

	md, err := creds.GetRequestMetadata(context.Background())
	if err != nil {
		t.Fatalf("GetRequestMetadata: %v", err)
	}
	if got := md["authorization"]; got != "Bearer tok-1" {
		t.Fatalf("authorization = %q, want %q", got, "Bearer tok-1")
	}
	form := lastForm()
	if got := form["audience"]; len(got) != 1 || got[0] != IngestAudience {
		t.Fatalf("audience form field = %v, want [%s]", got, IngestAudience)
	}
}

func TestBearerCredentialsDoesNotRequireTransportSecurity(t *testing.T) {
	creds := NewIngestCredentials(context.Background(), "http://unused", "id", "secret")
	if creds.RequireTransportSecurity() {
		t.Error("RequireTransportSecurity() = true, want false (the platform's internal gRPC is plaintext)")
	}
}
