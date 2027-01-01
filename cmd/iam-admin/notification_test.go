package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/platformevents"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// captureNotificationIngest is a stand-in notification-worker that records
// each event's type.
type captureNotificationIngest struct {
	notificationv1.UnimplementedNotificationIngestServiceServer

	mu         sync.Mutex
	eventTypes []string
}

func (c *captureNotificationIngest) PublishEvents(_ context.Context, req *notificationv1.PublishEventsRequest) (*notificationv1.PublishEventsResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	results := make([]*notificationv1.EventResult, len(req.GetEvents()))
	for i, e := range req.GetEvents() {
		c.eventTypes = append(c.eventTypes, e.GetEventType())
		results[i] = &notificationv1.EventResult{NotificationEventId: e.GetNotificationEventId(), Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
	}
	return &notificationv1.PublishEventsResponse{Results: results}, nil
}

func TestNewNotificationRecorder_IsAnInertRecorderWhenNoWorkerIsConfigured(t *testing.T) {
	// Arrange
	cfg := config{NotificationSourceService: "iam"}

	// Act
	rec, shutdown, err := newNotificationRecorder(context.Background(), cfg, nil)

	// Assert
	if err != nil {
		t.Fatalf("newNotificationRecorder: %v", err)
	}
	rec.Record(context.Background(), platformevents.Event{}) // must not panic or block
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestNewNotificationRecorder_FetchesTheIngestTokenFromHydrasPublicTokenEndpoint(t *testing.T) {
	// Arrange: IAM Admin has no separate token URL setting; like newAuditRecorder
	// it derives one from HydraPublicURL.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ingest := &captureNotificationIngest{}
	srv := grpc.NewServer()
	notificationv1.RegisterNotificationIngestServiceServer(srv, ingest)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	var mu sync.Mutex
	var paths []string
	var audiences []string
	hydra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		paths = append(paths, r.URL.Path)
		audiences = append(audiences, r.PostForm.Get("audience"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ingest-token", "token_type": "bearer", "expires_in": 600})
	}))
	t.Cleanup(hydra.Close)

	cfg := config{
		NotificationWorkerAddr:    lis.Addr().String(),
		NotificationSourceService: "iam",
		HydraPublicURL:            hydra.URL + "/", // a trailing slash must not double up
		HydraClientID:             "iam-admin",
		HydraClientSecret:         "secret",
	}
	rec, shutdown, err := newNotificationRecorder(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("newNotificationRecorder: %v", err)
	}

	// Act
	rec.Record(context.Background(), platformevents.Event{
		EventType: "access_request.approved", Scope: platformevents.ScopePrincipal, PrincipalID: "user-1",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown (flushes the queue): %v", err)
	}

	// Assert
	mu.Lock()
	defer mu.Unlock()
	if len(paths) == 0 || paths[0] != "/oauth2/token" {
		t.Errorf("token requests went to %v, want /oauth2/token", paths)
	}
	if len(audiences) == 0 || audiences[0] != platformevents.IngestAudience {
		t.Errorf("token audiences = %v, want %s", audiences, platformevents.IngestAudience)
	}
	ingest.mu.Lock()
	defer ingest.mu.Unlock()
	if len(ingest.eventTypes) != 1 || ingest.eventTypes[0] != "access_request.approved" {
		t.Errorf("worker received event_types %v, want [access_request.approved]", ingest.eventTypes)
	}
}
