package e2e

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/oklog/ulid/v2"
	"google.golang.org/grpc"

	notificationdbtest "github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"

	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/notification"
)

// notificationE2ESourceService is the trusted system service name the event
// in this test is published under (arbitrary; only needs to match between
// RegisterTrustedSystemService and platformevents.Config.SourceService).
const notificationE2ESourceService = "project"

// notificationE2ESettleTimeout bounds how long the test waits for the
// sender's queue to drain and for a real-time watch to observe an event.
const notificationE2ESettleTimeout = 5 * time.Second

// startNotificationIngest serves the real NotificationIngestService handler
// behind the real auth interceptor (the way cmd/notification-worker
// assembles them, minus fan-out since this test only exercises PRINCIPAL
// scope - fan-out is a no-op for it regardless, design doc 4章). Tokens are
// verified against the harness's Hydra for the ingest audience only. events
// also backs Notify (real-time wake, design doc 6章).
func startNotificationIngest(t *testing.T, h *platformStatusHarness, events *notificationrepo.EventRepository) (addr string) {
	t.Helper()
	addr, _ = startNotificationIngestWithFanOut(t, h, events, nil)
	return addr
}

// startNotificationIngestWithFanOut is startNotificationIngest with a
// PROJECT/OPERATOR scope fan-out wired in (nil leaves such events unresolved).
// PublishEvents only stores them and marks them pending (the fan-out is
// asynchronous in production, resolved by FanOutWorker), so the returned drain
// runs one worker pass synchronously - call it after the sender's Flush and
// before asserting on recipients. It is a no-op without a fan-out.
func startNotificationIngestWithFanOut(t *testing.T, h *platformStatusHarness, events *notificationrepo.EventRepository, fanOut notification.RecipientFanOut) (addr string, drain func()) {
	t.Helper()
	verifier, err := tokenverify.NewJWKSVerifier(context.Background(), h.hydra.PublicBaseURL+"/.well-known/jwks.json", h.hydra.Issuer, platformevents.IngestAudience)
	if err != nil {
		t.Fatalf("build ingest verifier: %v", err)
	}
	ingest := notification.NewIngestServer(notification.IngestDeps{Store: events, FanOutQueued: fanOut != nil, Notify: events})
	auth := notification.NewIngestAuthInterceptor(verifier, nil, nil)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(auth))
	notificationv1.RegisterNotificationIngestServiceServer(srv, ingest)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	drain = func() {}
	if fanOut != nil {
		worker := notification.NewFanOutWorker(events, fanOut, notification.FanOutWorkerConfig{}, nil)
		drain = func() {
			t.Helper()
			if _, err := worker.RunOnce(context.Background()); err != nil {
				t.Fatalf("drain the fan-out queue: %v", err)
			}
		}
	}
	return lis.Addr().String(), drain
}

// TestNotificationIngestToQuery_PublishedEventIsVisibleViaListAndWatch covers
// docs/todo/notification-service-implementation-todo.md Phase 7's remaining e2e
// item: a source service publishes a PRINCIPAL-scope event through the real
// notification-worker ingest path (real Hydra tokens, the real auth
// interceptor and ingest handler), and it becomes visible to its recipient
// through both ListNotifications and a live WatchNotifications stream, all
// backed by a real Postgres (LISTEN/NOTIFY included, design doc 6章).
func TestNotificationIngestToQuery_PublishedEventIsVisibleViaListAndWatch(t *testing.T) {
	ctx := context.Background()
	h := startPlatformStatusHarness(t)
	pool := notificationdbtest.NewPostgres(t)
	events := notificationrepo.NewEventRepository(pool)
	reads := notificationrepo.NewReadRepository(pool)

	// The query side: QueryServer behind the real ForwardAuth middleware,
	// with a Broker fed by a real Postgres LISTEN session (the way
	// cmd/notification-admin wires them).
	broker := notification.NewBroker()
	listenerCtx, cancelListener := context.WithCancel(ctx)
	listenerDone := make(chan struct{})
	go func() {
		defer close(listenerDone)
		notification.NewListener(pool, broker, nil).Run(listenerCtx)
	}()
	t.Cleanup(func() {
		cancelListener()
		<-listenerDone
	})

	queryServer, err := notification.NewQueryServer(notification.QueryDeps{Events: events, Reads: reads, Broker: broker})
	if err != nil {
		t.Fatalf("build query server: %v", err)
	}
	queryVerifier, err := forwardauth.NewJWKSVerifier(ctx, h.hydra.PublicBaseURL+"/.well-known/jwks.json", h.hydra.Issuer, e2eAudience)
	if err != nil {
		t.Fatalf("build forwardauth verifier: %v", err)
	}
	queryPath, queryHandler := serveHandler(notificationv1connect.RegisterNotificationServiceHandler, queryServer)
	queryMux := http.NewServeMux()
	queryMux.Handle(queryPath, forwardAuthMiddleware(queryVerifier, queryHandler))
	queryLis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen (query): %v", err)
	}
	queryServerHTTP := &http.Server{Handler: queryMux}
	go func() { _ = queryServerHTTP.Serve(queryLis) }()
	t.Cleanup(func() { _ = queryServerHTTP.Close() })
	notifClient := notificationv1connect.NewNotificationServiceClient(connect.NewClient(connecthttp.NewTransport(http.DefaultClient, "http://"+queryLis.Addr().String(), connecthttp.WithReadMaxBytes(0))))

	ingestAddr := startNotificationIngest(t, h, events)

	// A trusted system service, registered the way an Operator would in
	// production, is the event's source (ADR-0050/0025 reused).
	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken
	trustedID, clientID, clientSecret := h.createServiceAccount(t, "notification-e2e-project-service")
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: trustedID, ServiceName: notificationE2ESourceService,
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}

	// The recipient: the same logged-in user as above, identified by its own
	// resolved principal id (WhoAmI), the way a real caller would be.
	who, err := h.platform.WhoAmI(connecttest.ClientRequest(ctx, bearer(&iamv1.WhoAmIRequest{}, operatorToken)))
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	recipientID := who.GetUserId()
	if recipientID == "" {
		t.Fatal("WhoAmI returned an empty UserId")
	}

	sender, err := platformevents.Dial(ingestAddr, platformevents.Config{
		SourceService:  notificationE2ESourceService,
		FlushInterval:  10 * time.Millisecond,
		RequestTimeout: 2 * time.Second,
		BackoffInitial: 20 * time.Millisecond,
		BackoffMax:     100 * time.Millisecond,
	}, grpc.WithPerRPCCredentials(platformevents.NewIngestCredentials(ctx, h.hydra.PublicBaseURL+"/oauth2/token", clientID, clientSecret)))
	if err != nil {
		t.Fatalf("platformevents.Dial: %v", err)
	}
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), notificationE2ESettleTimeout)
		defer cancel()
		_ = sender.Shutdown(shutdownCtx)
	})

	// Act: open the watch stream before publishing, exactly like a Web
	// Console tab already open when a notification arrives.
	//
	// The connect client's WatchNotifications call does not return until the
	// server writes its first message (an HTTP response's headers are only
	// flushed on the handler's first write) - since WatchNotifications only
	// ever streams events that occur after the stream opens
	// (db/notificationrepo.EventRepository.Watermark's doc comment: "the RPC
	// delivers new events only"), that first write cannot happen until the
	// event below is published. So the whole call+receive must run in its
	// own goroutine: running it inline here would deadlock this goroutine
	// against the Record/Flush below that is what unblocks it.
	watchCtx, cancelWatch := context.WithCancel(ctx)
	defer cancelWatch()
	watched := make(chan *notificationv1.Notification, 1)
	watchErr := make(chan error, 1)
	go func() {
		stream, err := notifClient.WatchNotifications(connecttest.ClientRequest(connecttest.WithRequest(t, watchCtx, bearer(&notificationv1.WatchNotificationsRequest{}, operatorToken))))
		if err != nil {
			watchErr <- err
			return
		}
		msg, err := stream.Receive()
		if err != nil {
			watchErr <- err
			return
		}
		watched <- msg
	}()
	// Gives the goroutine above time to reach Broker.Subscribe/Watermark
	// before the event is published: WatchNotifications only streams events
	// that occur after that point, so publishing too early (before
	// Subscribe/Watermark ran) would make the watch miss it by design.
	time.Sleep(300 * time.Millisecond)

	notificationID := ulid.Make().String()
	sender.Record(ctx, platformevents.Event{
		ID:          notificationID,
		EventType:   "e2e.notification.published",
		Scope:       platformevents.ScopePrincipal,
		Severity:    platformevents.SeverityInfo,
		PrincipalID: recipientID,
		Payload:     `{"hello":"world"}`,
	})
	flushCtx, cancelFlush := context.WithTimeout(ctx, notificationE2ESettleTimeout)
	defer cancelFlush()
	if err := sender.Flush(flushCtx); err != nil {
		t.Fatalf("flush sender: %v", err)
	}

	// Assert: visible via ListNotifications.
	listResp, err := notifClient.ListNotifications(connecttest.ClientRequest(connecttest.WithRequest(t, ctx, bearer(&notificationv1.ListNotificationsRequest{PageSize: 10}, operatorToken))))
	if err != nil {
		t.Fatalf("ListNotifications: %v", err)
	}
	var found *notificationv1.Notification
	for _, n := range listResp.GetNotifications() {
		if n.GetNotificationId() == notificationID {
			found = n
			break
		}
	}
	if found == nil {
		t.Fatalf("ListNotifications did not return the published event, got %+v", listResp.GetNotifications())
	}
	// notification_events.payload is jsonb, which Postgres re-serializes
	// canonically (e.g. a space after ":") on the way back out, so the
	// payload is compared structurally rather than as an exact string.
	var payload struct {
		Hello string `json:"hello"`
	}
	if err := json.Unmarshal([]byte(found.GetPayload()), &payload); err != nil {
		t.Fatalf("unmarshal returned payload %q: %v", found.GetPayload(), err)
	}
	if found.GetEventType() != "e2e.notification.published" || found.GetSourceService() != notificationE2ESourceService ||
		found.GetPrincipalId() != recipientID || payload.Hello != "world" || found.GetReadTime() != nil {
		t.Errorf("ListNotifications returned %+v, want the published event, unread, for recipient %s", found, recipientID)
	}

	// Assert: also delivered live via WatchNotifications.
	select {
	case n := <-watched:
		if n.GetNotificationId() != notificationID || n.GetPrincipalId() != recipientID {
			t.Errorf("WatchNotifications delivered %+v, want the published event for recipient %s", n, recipientID)
		}
	case err := <-watchErr:
		t.Fatalf("WatchNotifications: %v", err)
	case <-time.After(notificationE2ESettleTimeout):
		t.Fatal("WatchNotifications did not deliver the published event in time")
	}
}
