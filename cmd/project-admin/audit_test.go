package main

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

// captureIngest is a stand-in audit-writer that records what a sender sent:
// the bearer token on the call and every event's source_service.
type captureIngest struct {
	auditv1.UnimplementedAuditIngestServiceServer

	mu      sync.Mutex
	auth    []string
	sources []string
	ids     []string
}

func (c *captureIngest) RecordEvents(ctx context.Context, req *auditv1.RecordEventsRequest) (*auditv1.RecordEventsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.auth = append(c.auth, md.Get("authorization")...)
	results := make([]*auditv1.EventResult, len(req.GetEvents()))
	for i, e := range req.GetEvents() {
		c.sources = append(c.sources, e.GetSourceService())
		c.ids = append(c.ids, e.GetAuditEventId())
		results[i] = &auditv1.EventResult{AuditEventId: e.GetAuditEventId(), Status: auditv1.EventStatus_EVENT_STATUS_ACCEPTED}
	}
	return &auditv1.RecordEventsResponse{Results: results}, nil
}

func startCaptureIngest(t *testing.T) (*captureIngest, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ingest := &captureIngest{}
	srv := grpc.NewServer()
	auditv1.RegisterAuditIngestServiceServer(srv, ingest)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return ingest, lis.Addr().String()
}

// startTokenEndpoint serves a Hydra-shaped client_credentials endpoint and
// records the form each request carried.
func startTokenEndpoint(t *testing.T) (url string, forms func() []map[string][]string) {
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

func TestNewAuditRecorder_IsAnInertRecorderWhenNoWriterIsConfigured(t *testing.T) {
	// Arrange
	cfg := config{AuditSourceService: "project"}

	// Act
	rec, shutdown, err := newAuditRecorder(context.Background(), cfg, nil)

	// Assert
	if err != nil {
		t.Fatalf("newAuditRecorder: %v", err)
	}
	if rec == nil {
		t.Fatal("recorder is nil, want a recorder that discards")
	}
	rec.Record(context.Background(), auditlog.Event{}) // must not panic or block
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestNewAuditRecorder_SendsEventsAsTheConfiguredSourceWithTheIngestToken(t *testing.T) {
	// Arrange
	ingest, addr := startCaptureIngest(t)
	tokenURL, tokenForms := startTokenEndpoint(t)
	cfg := config{
		AuditWriterAddr:    addr,
		AuditSourceService: "project",
		HydraTokenURL:      tokenURL,
		HydraClientID:      "project-service",
		HydraClientSecret:  "secret",
	}
	rec, shutdown, err := newAuditRecorder(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("newAuditRecorder: %v", err)
	}

	// Act
	rec.Record(context.Background(), auditlog.Event{
		ProjectID: "proj-1", ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "project.projects.create", Outcome: auditlog.OutcomeSuccess,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown (flushes the queue): %v", err)
	}

	// Assert
	ingest.mu.Lock()
	defer ingest.mu.Unlock()
	if len(ingest.sources) != 1 || ingest.sources[0] != "project" {
		t.Errorf("writer received sources %v, want [project]", ingest.sources)
	}
	if len(ingest.auth) == 0 || ingest.auth[0] != "Bearer ingest-token" {
		t.Errorf("writer received authorization %v, want [Bearer ingest-token]", ingest.auth)
	}
	forms := tokenForms()
	if len(forms) == 0 || len(forms[0]["audience"]) != 1 || forms[0]["audience"][0] != auditlog.IngestAudience {
		t.Errorf("token request forms = %v, want audience %s (not the gateway audience)", forms, auditlog.IngestAudience)
	}
}

func TestNewAuditRecorder_KeepsDeliveringAfterTheStartupContextIsCancelled(t *testing.T) {
	// Arrange: the context given at startup is cancelled when the process is told
	// to stop, but the final flush still has to fetch a token to send what is
	// queued, so the recorder must not tie its token requests to that context.
	ingest, addr := startCaptureIngest(t)
	tokenURL, _ := startTokenEndpoint(t)
	cfg := config{
		AuditWriterAddr:    addr,
		AuditSourceService: "project",
		HydraTokenURL:      tokenURL,
		HydraClientID:      "project-service",
		HydraClientSecret:  "secret",
	}
	startupCtx, cancelStartup := context.WithCancel(context.Background())
	rec, shutdown, err := newAuditRecorder(startupCtx, cfg, nil)
	if err != nil {
		t.Fatalf("newAuditRecorder: %v", err)
	}

	// Act
	cancelStartup()
	rec.Record(context.Background(), auditlog.Event{
		ProjectID: "proj-1", ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "project.projects.delete", Outcome: auditlog.OutcomeDenied,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	// Assert
	ingest.mu.Lock()
	defer ingest.mu.Unlock()
	if len(ingest.sources) != 1 {
		t.Errorf("writer received %d events after the startup context was cancelled, want 1", len(ingest.sources))
	}
}
