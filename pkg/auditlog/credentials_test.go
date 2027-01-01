package auditlog_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// tokenServer is a Hydra token endpoint double that records the form each
// client-credentials request carried.
type tokenServer struct {
	requests atomic.Int32
	lastForm atomic.Value // map[string][]string
	user     atomic.Value // clientID
	status   int
}

func (s *tokenServer) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse token request form: %v", err)
		}
		s.lastForm.Store(map[string][]string(r.PostForm))
		if id, _, ok := r.BasicAuth(); ok {
			s.user.Store(id)
		}
		if s.status != 0 && s.status != http.StatusOK {
			w.WriteHeader(s.status)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok-1", "token_type": "bearer", "expires_in": 3600})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestIngestAudience_matchesTheValueIAMAdminGrantsAndTheWriterVerifies(t *testing.T) {
	// The three places that spell the audience (IAM Admin's Hydra grant,
	// this client, the writer's default) must agree, or every ingest call is
	// rejected with Unauthenticated.
	if auditlog.IngestAudience != hydralogin.AuditIngestAudience {
		t.Fatalf("auditlog.IngestAudience = %q, hydralogin.AuditIngestAudience = %q", auditlog.IngestAudience, hydralogin.AuditIngestAudience)
	}
}

func TestNewIngestCredentials_requestsTheDedicatedAudienceNotTheGatewayOne(t *testing.T) {
	// Arrange
	ts := &tokenServer{}
	srv := ts.start(t)
	creds := auditlog.NewIngestCredentials(context.Background(), srv.URL, "project-admin-client", "s3cret")

	// Act
	md, err := creds.GetRequestMetadata(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("GetRequestMetadata: %v", err)
	}
	form := ts.lastForm.Load().(map[string][]string)
	if got := form["audience"]; len(got) != 1 || got[0] != hydralogin.AuditIngestAudience {
		t.Fatalf("token request audience = %v, want only [%s]", got, hydralogin.AuditIngestAudience)
	}
	if got := form["grant_type"]; len(got) != 1 || got[0] != "client_credentials" {
		t.Fatalf("token request grant_type = %v, want [client_credentials]", got)
	}
	if got := ts.user.Load(); got != "project-admin-client" {
		t.Fatalf("token request authenticated as %v, want project-admin-client", got)
	}
	if md["authorization"] != "Bearer tok-1" {
		t.Fatalf("authorization metadata = %q, want %q", md["authorization"], "Bearer tok-1")
	}
}

func TestNewIngestCredentials_worksOverPlaintextGRPC(t *testing.T) {
	// The platform's internal gRPC has no TLS yet (audit-log-design.md 3.1);
	// credentials that demand transport security would fail every RPC.
	creds := auditlog.NewIngestCredentials(context.Background(), "http://unused.invalid/oauth2/token", "c", "s")

	if creds.RequireTransportSecurity() {
		t.Fatalf("RequireTransportSecurity() = true, want false for plaintext internal gRPC")
	}
}

func TestNewIngestCredentials_reusesTheTokenUntilItExpires(t *testing.T) {
	// Arrange: one token request per ~10 minutes, not one per RPC (ADR-0050).
	ts := &tokenServer{}
	srv := ts.start(t)
	creds := auditlog.NewIngestCredentials(context.Background(), srv.URL, "c", "s")

	// Act
	for i := range 5 {
		if _, err := creds.GetRequestMetadata(context.Background()); err != nil {
			t.Fatalf("GetRequestMetadata #%d: %v", i, err)
		}
	}

	// Assert
	if got := ts.requests.Load(); got != 1 {
		t.Fatalf("token endpoint hit %d times for 5 RPCs, want 1", got)
	}
}

func TestNewIngestCredentials_surfacesATokenEndpointFailure(t *testing.T) {
	// Arrange: e.g. Hydra refusing the ingest audience for a service that is
	// not (or no longer) a trusted system service.
	ts := &tokenServer{status: http.StatusBadRequest}
	srv := ts.start(t)
	creds := auditlog.NewIngestCredentials(context.Background(), srv.URL, "c", "s")

	// Act
	md, err := creds.GetRequestMetadata(context.Background())

	// Assert
	if err == nil {
		t.Fatalf("GetRequestMetadata returned nil error, metadata %v", md)
	}
	if len(md) != 0 {
		t.Fatalf("metadata = %v on failure, want none (never send a stale or empty bearer)", md)
	}
}

func TestNewIngestCredentials_failsFastWhenTheTokenEndpointHangs(t *testing.T) {
	// Arrange: a hung Hydra must fail the RPC, not block every ingest call
	// behind the token source's lock forever.
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); srv.Close() })
	defer auditlog.SetTokenRequestTimeout(100 * time.Millisecond)()
	creds := auditlog.NewIngestCredentials(context.Background(), srv.URL, "c", "s")

	// Act
	start := time.Now()
	_, err := creds.GetRequestMetadata(context.Background())

	// Assert
	if err == nil {
		t.Fatalf("GetRequestMetadata returned nil error for a hung token endpoint")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("GetRequestMetadata took %v, want it bounded by the token request timeout", elapsed)
	}
}
