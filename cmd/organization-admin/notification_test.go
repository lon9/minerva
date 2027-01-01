package main

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/lon9/minerva/pkg/platformevents"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

// captureNotificationIngest is a stand-in notification-worker that records
// what a sender sent: the bearer token on the call and every event's type.
type captureNotificationIngest struct {
	notificationv1.UnimplementedNotificationIngestServiceServer

	mu         sync.Mutex
	auth       []string
	eventTypes []string
}

func (c *captureNotificationIngest) PublishEvents(ctx context.Context, req *notificationv1.PublishEventsRequest) (*notificationv1.PublishEventsResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.auth = append(c.auth, md.Get("authorization")...)
	results := make([]*notificationv1.EventResult, len(req.GetEvents()))
	for i, e := range req.GetEvents() {
		c.eventTypes = append(c.eventTypes, e.GetEventType())
		results[i] = &notificationv1.EventResult{NotificationEventId: e.GetNotificationEventId(), Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
	}
	return &notificationv1.PublishEventsResponse{Results: results}, nil
}

func startCaptureNotificationIngest(t *testing.T) (*captureNotificationIngest, string) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ingest := &captureNotificationIngest{}
	srv := grpc.NewServer()
	notificationv1.RegisterNotificationIngestServiceServer(srv, ingest)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return ingest, lis.Addr().String()
}

func TestNewNotificationRecorder_IsAnInertRecorderWhenNoWorkerIsConfigured(t *testing.T) {
	// Arrange
	cfg := config{NotificationSourceService: "organization"}

	// Act
	rec, shutdown, err := newNotificationRecorder(context.Background(), cfg, nil)

	// Assert
	if err != nil {
		t.Fatalf("newNotificationRecorder: %v", err)
	}
	if rec == nil {
		t.Fatal("recorder is nil, want a recorder that discards")
	}
	rec.Record(context.Background(), platformevents.Event{}) // must not panic or block
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestNewNotificationRecorder_SendsEventsAsTheConfiguredSourceWithTheIngestToken(t *testing.T) {
	// Arrange
	ingest, addr := startCaptureNotificationIngest(t)
	tokenURL, tokenForms := startTokenEndpoint(t)
	cfg := config{
		NotificationWorkerAddr:    addr,
		NotificationSourceService: "organization",
		HydraTokenURL:             tokenURL,
		HydraClientID:             "organization-service",
		HydraClientSecret:         "secret",
	}
	rec, shutdown, err := newNotificationRecorder(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("newNotificationRecorder: %v", err)
	}

	// Act
	rec.Record(context.Background(), platformevents.Event{
		EventType: "organization.created", Scope: platformevents.ScopePrincipal, PrincipalID: "user-1",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown (flushes the queue): %v", err)
	}

	// Assert
	ingest.mu.Lock()
	defer ingest.mu.Unlock()
	if len(ingest.eventTypes) != 1 || ingest.eventTypes[0] != "organization.created" {
		t.Errorf("worker received event_types %v, want [organization.created]", ingest.eventTypes)
	}
	if len(ingest.auth) == 0 || ingest.auth[0] != "Bearer ingest-token" {
		t.Errorf("worker received authorization %v, want [Bearer ingest-token]", ingest.auth)
	}
	forms := tokenForms()
	if len(forms) == 0 || len(forms[0]["audience"]) != 1 || forms[0]["audience"][0] != platformevents.IngestAudience {
		t.Errorf("token request forms = %v, want audience %s (not the gateway audience)", forms, platformevents.IngestAudience)
	}
}
