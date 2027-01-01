package auditlog_test

import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/lon9/minerva/pkg/auditlog"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
)

// captureWriter is a stand-in audit-writer that records the bearer token and
// every event's source_service it was sent.
type captureWriter struct {
	auditv1.UnimplementedAuditIngestServiceServer

	mu      sync.Mutex
	auth    []string
	sources []string
}

func (c *captureWriter) RecordEvents(ctx context.Context, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.auth = append(c.auth, md.Get("authorization")...)
	results := make([]*auditv1.EventResult, len(req.GetEvents()))
	for i, e := range req.GetEvents() {
		c.sources = append(c.sources, e.GetSourceService())
		results[i] = &auditv1.EventResult{AuditEventId: e.GetAuditEventId(), Status: auditv1.EventStatus_EVENT_STATUS_ACCEPTED}
	}
	return &auditv1.RecordEventsResponse{Results: results}, nil
}

func startCaptureWriter(t *testing.T) (*captureWriter, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	w := &captureWriter{}
	srv := grpc.NewServer()
	auditv1.RegisterAuditIngestServiceServer(srv, w)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return w, lis.Addr().String()
}

// startIngestTokenEndpoint serves a Hydra-shaped client_credentials endpoint
// and records each request's form.
func startIngestTokenEndpoint(t *testing.T) (url string, forms func() []map[string][]string) {
	t.Helper()
	var mu sync.Mutex
	var got []map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		form := map[string][]string{}
		maps.Copy(form, r.PostForm)
		got = append(got, form)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ingest-token", "token_type": "bearer", "expires_in": 600})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []map[string][]string {
		mu.Lock()
		defer mu.Unlock()
		return append([]map[string][]string(nil), got...)
	}
}

func TestConnect_ReturnsAnInertRecorderWhenNoWriterIsConfigured(t *testing.T) {
	// Arrange
	cfg := auditlog.SenderConfig{SourceService: "iam"}

	// Act
	rec, shutdown, err := auditlog.Connect(context.Background(), cfg)

	// Assert
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if rec == nil {
		t.Fatal("recorder is nil, want one that discards")
	}
	rec.Record(context.Background(), auditlog.Event{}) // must not panic or block
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestConnect_SendsEventsAsTheConfiguredSourceWithTheIngestToken(t *testing.T) {
	// Arrange
	writer, addr := startCaptureWriter(t)
	tokenURL, tokenForms := startIngestTokenEndpoint(t)
	rec, shutdown, err := auditlog.Connect(context.Background(), auditlog.SenderConfig{
		WriterAddr:    addr,
		SourceService: "iam",
		TokenURL:      tokenURL,
		ClientID:      "iam-service",
		ClientSecret:  "secret",
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Act
	rec.Record(context.Background(), auditlog.Event{
		ProjectID: "proj-1", ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "iam.groups.create", Outcome: auditlog.OutcomeSuccess,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown (flushes the queue): %v", err)
	}

	// Assert
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if len(writer.sources) != 1 || writer.sources[0] != "iam" {
		t.Errorf("writer received sources %v, want [iam]", writer.sources)
	}
	if len(writer.auth) == 0 || writer.auth[0] != "Bearer ingest-token" {
		t.Errorf("writer received authorization %v, want [Bearer ingest-token]", writer.auth)
	}
	forms := tokenForms()
	if len(forms) == 0 || len(forms[0]["audience"]) != 1 || forms[0]["audience"][0] != auditlog.IngestAudience {
		t.Errorf("token request forms = %v, want audience %s (not the gateway audience)", forms, auditlog.IngestAudience)
	}
}

func TestConnect_KeepsDeliveringAfterTheStartupContextIsCancelled(t *testing.T) {
	// Arrange: the startup context is cancelled when the process is told to
	// stop, but the final flush still has to fetch a token to send what is
	// queued, so token requests must not be tied to that context.
	writer, addr := startCaptureWriter(t)
	tokenURL, _ := startIngestTokenEndpoint(t)
	startupCtx, cancelStartup := context.WithCancel(context.Background())
	rec, shutdown, err := auditlog.Connect(startupCtx, auditlog.SenderConfig{
		WriterAddr:    addr,
		SourceService: "iam",
		TokenURL:      tokenURL,
		ClientID:      "iam-service",
		ClientSecret:  "secret",
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Act
	cancelStartup()
	rec.Record(context.Background(), auditlog.Event{
		ProjectID: "proj-1", ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "iam.groups.delete", Outcome: auditlog.OutcomeDenied,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	// Assert
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if len(writer.sources) != 1 {
		t.Errorf("writer received %d events after the startup context was cancelled, want 1", len(writer.sources))
	}
}

func TestConnect_RejectsAnInvalidSourceServiceWhenAWriterIsConfigured(t *testing.T) {
	// Arrange: the writer refuses any other name and the sender resends refused
	// batches, so a bad name would only show as a growing queue.
	cfg := auditlog.SenderConfig{WriterAddr: "127.0.0.1:1", SourceService: "IAM Admin"}

	// Act
	_, _, err := auditlog.Connect(context.Background(), cfg)

	// Assert
	if err == nil {
		t.Fatal("Connect returned nil error, want the invalid source_service refused")
	}
}

func TestValidSourceService(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"lowercase word", "iam", true},
		{"hyphenated", "project-admin", true},
		{"starts with digit", "1st", true},
		{"empty", "", false},
		{"uppercase", "IAM", false},
		{"leading hyphen", "-iam", false},
		{"space", "iam admin", false},
		{"trailing newline", "iam\n", false},
		{"64 characters", "a123456789012345678901234567890123456789012345678901234567890123", false},
		{"63 characters", "a12345678901234567890123456789012345678901234567890123456789012", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := auditlog.ValidSourceService(tt.in); got != tt.want {
				t.Errorf("ValidSourceService(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestValidProjectID(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"lowercase uuid", "3f2b8c1e-9d4a-4f6b-8a1c-2e5d7b9c0a11", true},
		{"uppercase uuid", "3F2B8C1E-9D4A-4F6B-8A1C-2E5D7B9C0A11", true},
		{"the internal project's nil uuid", "00000000-0000-0000-0000-000000000000", true},
		{"empty", "", false},
		{"free text", "proj-1", false},
		{"uuid without hyphens", "3f2b8c1e9d4a4f6b8a1c2e5d7b9c0a11", false},
		{"uuid with a trailing newline", "3f2b8c1e-9d4a-4f6b-8a1c-2e5d7b9c0a11\n", false},
		{"uuid with a suffix", "3f2b8c1e-9d4a-4f6b-8a1c-2e5d7b9c0a11-x", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := auditlog.ValidProjectID(tt.in); got != tt.want {
				t.Errorf("ValidProjectID(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}
