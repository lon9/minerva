package platformevents

import (
	"context"
	"encoding/json"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/platformtls/platformtlstest"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

func TestConnect_withAPrivateCADeliversOverTLS(t *testing.T) {
	// Arrange
	hydra, caFile := platformtlstest.Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "token_type": "Bearer", "expires_in": 3600})
	}))
	var received atomic.Int32
	worker := &stubIngestServer{respond: func(req *notificationv1.PublishEventsRequest) *notificationv1.PublishEventsResponse {
		results := make([]*notificationv1.EventResult, len(req.Events))
		for i, e := range req.Events {
			results[i] = &notificationv1.EventResult{NotificationEventId: e.NotificationEventId, Status: notificationv1.EventStatus_EVENT_STATUS_ACCEPTED}
		}
		received.Add(int32(len(req.Events)))
		return &notificationv1.PublishEventsResponse{Results: results}
	}}
	addr := platformtlstest.GRPC(t, hydra, func(s *grpc.Server) { notificationv1.RegisterNotificationIngestServiceServer(s, worker) })

	// Act
	recorder, shutdown, err := Connect(context.Background(), SenderConfig{
		WorkerAddr: addr, SourceService: "build-w2", TokenURL: hydra.URL, ClientID: "id", ClientSecret: "secret", CAFile: caFile,
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	recorder.Record(context.Background(), Event{ID: "a", EventType: "build.succeeded"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	// Assert
	if received.Load() != 1 {
		t.Errorf("the worker received %d events, want 1", received.Load())
	}
}

func TestConnect_refusesAnUnreadableCAFile(t *testing.T) {
	_, _, err := Connect(context.Background(), SenderConfig{WorkerAddr: "127.0.0.1:1", SourceService: "build", CAFile: "/nonexistent/ca.crt"})
	if err == nil {
		t.Fatal("Connect with a missing CA file: want an error")
	}
}
