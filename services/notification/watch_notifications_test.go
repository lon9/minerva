package notification

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"github.com/lon9/minerva/db/notificationrepo"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
)

// newWatchTestServer mounts srv behind a real Connect handler (server
// streaming's connect.ServerStream has no exported constructor, so
// WatchNotifications can only be driven end-to-end over HTTP, unlike the
// unary RPCs above).
func newWatchTestServer(t *testing.T, srv notificationv1connect.NotificationServiceHandler) notificationv1connect.NotificationServiceClient {
	t.Helper()
	rpc := connect.NewServer()
	notificationv1connect.RegisterNotificationServiceHandler(rpc, srv)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, rpc)
	httpSrv := httptest.NewServer(mux)
	t.Cleanup(httpSrv.Close)
	return notificationv1connect.NewNotificationServiceClient(connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL, connecthttp.WithReadMaxBytes(0))))
}

func TestQueryServer_WatchNotificationsStreamsAnEventAlreadyPastTheWatermarkImmediately(t *testing.T) {
	// Arrange: simulates an event committed between Subscribe and the
	// initial Watermark query - it must still be delivered without needing a
	// wake (design doc 6章).
	events := &fakeEventReader{}
	events.sincePages = [][]notificationrepo.EventWithRead{
		{storedEvent("e1", "GLOBAL", time.Now().UTC())},
	}
	broker := NewBroker()
	srv, err := NewQueryServer(QueryDeps{Events: events, Reads: &fakeReadWriter{}, Broker: broker})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}
	client := newWatchTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := withUser(&notificationv1.WatchNotificationsRequest{}, "user-1")

	// Act
	stream, err := client.WatchNotifications(connecttest.ClientRequest(ctx, req))
	if err != nil {
		t.Fatalf("WatchNotifications: %v", err)
	}
	defer stream.Close()

	// Assert
	got1, err := stream.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got := got1.GetNotificationId(); got != "e1" {
		t.Fatalf("id = %q, want e1", got)
	}
}

func TestQueryServer_WatchNotificationsStreamsANewEventAfterAWake(t *testing.T) {
	// Arrange
	events := &fakeEventReader{}
	broker := NewBroker()
	srv, err := NewQueryServer(QueryDeps{Events: events, Reads: &fakeReadWriter{}, Broker: broker})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}
	client := newWatchTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req := withUser(&notificationv1.WatchNotificationsRequest{}, "user-1")

	// Act: the client's opening call blocks (under the hood, connect-go's
	// server-streaming client synchronously awaits the server's first
	// response write) until the server actually Sends something, so the
	// wake+push that produces that first Send must run concurrently rather
	// than after this call returns - exactly the concurrency a real
	// Listener/notification-worker write is relative to an already-open
	// client stream.
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && broker.subscriberCount("user-1") == 0 {
			time.Sleep(time.Millisecond)
		}
		events.pushSincePage(storedEvent("e2", "GLOBAL", time.Now().UTC()))
		broker.Publish("user-1")
	}()
	stream, err := client.WatchNotifications(connecttest.ClientRequest(ctx, req))
	if err != nil {
		t.Fatalf("WatchNotifications: %v", err)
	}
	defer stream.Close()

	// Assert
	got1, err := stream.Receive()
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if got := got1.GetNotificationId(); got != "e2" {
		t.Fatalf("id = %q, want e2", got)
	}
}

func TestQueryServer_WatchNotificationsRejectsARequestWithoutACaller(t *testing.T) {
	// Arrange
	srv, err := NewQueryServer(QueryDeps{Events: &fakeEventReader{}, Reads: &fakeReadWriter{}, Broker: NewBroker()})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}
	client := newWatchTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Act
	stream, err := client.WatchNotifications(ctx, &notificationv1.WatchNotificationsRequest{})
	if err != nil {
		t.Fatalf("WatchNotifications: %v", err)
	}
	defer stream.Close()

	// Assert
	if _, err = stream.Receive(); err == nil {
		t.Fatal("Receive succeeded, want Unauthenticated")
	}
	wantCode(t, err, connect.CodeUnauthenticated)
}

func TestNewQueryServerRefusesToStartWithoutABroker(t *testing.T) {
	_, err := NewQueryServer(QueryDeps{Events: &fakeEventReader{}, Reads: &fakeReadWriter{}})
	if err == nil {
		t.Fatal("NewQueryServer accepted a nil Broker")
	}
}

func TestQueryServer_WatchNotificationsEndsCleanlyAfterTheStreamLifetime(t *testing.T) {
	// Arrange
	events := &fakeEventReader{sincePages: [][]notificationrepo.EventWithRead{
		{storedEvent("e1", "GLOBAL", time.Now().UTC())},
	}}
	srv, err := NewQueryServer(QueryDeps{Events: events, Reads: &fakeReadWriter{}, Broker: NewBroker(), MaxStreamLifetime: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}
	client := newWatchTestServer(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := client.WatchNotifications(connecttest.ClientRequest(ctx, withUser(&notificationv1.WatchNotificationsRequest{}, "user-1")))
	if err != nil {
		t.Fatalf("WatchNotifications: %v", err)
	}
	defer stream.Close()
	if _, err := stream.Receive(); err != nil {
		t.Fatalf("Receive: %v", err)
	}

	// Act
	_, err = stream.Receive()

	// Assert
	if !errors.Is(err, io.EOF) {
		t.Fatalf("Receive after the lifetime = %v, want io.EOF", err)
	}
}
