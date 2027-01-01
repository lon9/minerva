package main

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	notificationdbtest "github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/notification"
)

// unimplementedNotification serves nothing: for tests that only exercise
// routing.
var unimplementedNotification = notificationv1connect.UnimplementedNotificationServiceHandler{}

// unimplementedPlatform serves nothing: for tests that only exercise routing.
var unimplementedPlatform = notificationv1connect.UnimplementedNotificationPlatformAdminServiceHandler{}

// neverReadNotificationEvents fails the test if a query reaches the event
// store - used to prove a denied caller never gets there.
type neverReadNotificationEvents struct{ t *testing.T }

func (n neverReadNotificationEvents) List(context.Context, string, notificationrepo.ListOptions) (notificationrepo.Page, error) {
	n.t.Error("List reached the event store")
	return notificationrepo.Page{}, nil
}

func (n neverReadNotificationEvents) Visible(context.Context, string, string) (bool, error) {
	n.t.Error("Visible reached the event store")
	return false, nil
}

func (n neverReadNotificationEvents) CountUnread(context.Context, string) (int64, error) {
	n.t.Error("CountUnread reached the event store")
	return 0, nil
}

func (n neverReadNotificationEvents) Watermark(context.Context, string) (notificationrepo.Cursor, error) {
	n.t.Error("Watermark reached the event store")
	return notificationrepo.Cursor{}, nil
}

func (n neverReadNotificationEvents) ListSince(context.Context, string, notificationrepo.Cursor, int) ([]notificationrepo.EventWithRead, error) {
	n.t.Error("ListSince reached the event store")
	return nil, nil
}

// neverWriteNotificationReads fails the test if a write reaches the read
// store - used to prove a denied caller never gets there.
type neverWriteNotificationReads struct{ t *testing.T }

func (n neverWriteNotificationReads) MarkRead(context.Context, string, string, time.Time) error {
	n.t.Error("MarkRead reached the read store")
	return nil
}

func (n neverWriteNotificationReads) MarkAllRead(context.Context, string, time.Time) (int64, error) {
	n.t.Error("MarkAllRead reached the read store")
	return 0, nil
}

// stubEventSender satisfies notification.EventSender with no real
// notification-worker connection: Flush always succeeds, so a caller
// admitted past the operator guard still gets a well-formed response.
type stubEventSender struct{}

func (stubEventSender) Record(context.Context, platformevents.Event) {}
func (stubEventSender) Flush(context.Context) error                  { return nil }

// stubEventReader/stubReadWriter satisfy notification.EventReader/ReadWriter
// with no real storage: they always return empty results, so a caller
// admitted past the operator guard still gets a well-formed (empty) 200.
type stubEventReader struct{}

func (stubEventReader) List(context.Context, string, notificationrepo.ListOptions) (notificationrepo.Page, error) {
	return notificationrepo.Page{}, nil
}
func (stubEventReader) Visible(context.Context, string, string) (bool, error) { return false, nil }
func (stubEventReader) CountUnread(context.Context, string) (int64, error)    { return 0, nil }
func (stubEventReader) Watermark(context.Context, string) (notificationrepo.Cursor, error) {
	return notificationrepo.Cursor{}, nil
}
func (stubEventReader) ListSince(context.Context, string, notificationrepo.Cursor, int) ([]notificationrepo.EventWithRead, error) {
	return nil, nil
}

type stubReadWriter struct{}

func (stubReadWriter) MarkRead(context.Context, string, string, time.Time) error { return nil }
func (stubReadWriter) MarkAllRead(context.Context, string, time.Time) (int64, error) {
	return 0, nil
}

func post(t *testing.T, mux http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// postPlatformList calls the platform ListNotifications RPC with the given
// ForwardAuth headers.
func postPlatformList(mux http.Handler, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/paas.notification.v1.NotificationPlatformAdminService/ListNotifications", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestNewHTTPMuxServesMetrics(t *testing.T) {
	// Arrange
	mux, err := newHTTPMux(unimplementedNotification)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}
	rec := httptest.NewRecorder()

	// Act
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", rec.Code)
	}
}

func TestNewHTTPMuxRoutesNotificationServiceToTheHandlerItIsGiven(t *testing.T) {
	// Arrange
	mux, err := newHTTPMux(unimplementedNotification)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	rec := post(t, mux, "/paas.notification.v1.NotificationService/ListNotifications")

	// Assert: Connect maps Unimplemented to 501, distinct from an unrouted 404,
	// proving the RPC is routed even though Phase 0 has no real logic behind it.
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("POST ListNotifications = %d, want 501", rec.Code)
	}
}

func TestNewHTTPMuxDoesNotServeThePlatformService(t *testing.T) {
	// Arrange: NotificationPlatformAdminService is Operator-only and
	// internal-only (design doc 7章); the public/tenant listener must not
	// carry it.
	mux, err := newHTTPMux(unimplementedNotification)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	rec := post(t, mux, "/paas.notification.v1.NotificationPlatformAdminService/ListNotifications")

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST ListNotifications (platform) = %d, want 404", rec.Code)
	}
}

func TestNewPlatformHTTPMuxRoutesNotificationPlatformAdminServiceToTheHandlerItIsGiven(t *testing.T) {
	// Arrange
	mux, err := newPlatformHTTPMux(unimplementedPlatform, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}

	// Act: the binding policy runs before the handler, so the request must
	// identify a caller to get that far.
	rec := postPlatformList(mux, map[string]string{
		forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "op-1",
		forwardauth.HeaderPrincipalOperator: "true",
	})

	// Assert: Connect maps Unimplemented to 501, distinct from an unrouted
	// 404, proving the RPC is routed even with a placeholder handler.
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("POST ListNotifications (platform) = %d, want 501", rec.Code)
	}
}

func TestNewPlatformHTTPMuxServesNothingButThePlatformService(t *testing.T) {
	// Arrange: the internal-only listener must not carry the tenant API or
	// /metrics (mirrors cmd/audit-admin's own platform mux).
	mux, err := newPlatformHTTPMux(unimplementedPlatform, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}

	// Act
	metricsRec := httptest.NewRecorder()
	mux.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	tenantRec := post(t, mux, "/paas.notification.v1.NotificationService/ListNotifications")

	// Assert
	if metricsRec.Code != http.StatusNotFound {
		t.Fatalf("GET /metrics on the platform mux = %d, want 404", metricsRec.Code)
	}
	if tenantRec.Code != http.StatusNotFound {
		t.Fatalf("POST ListNotifications (tenant) on the platform mux = %d, want 404", tenantRec.Code)
	}
}

func TestNewPlatformHTTPMuxGuardsTheRPCsWithTheOperatorClaim(t *testing.T) {
	// Arrange: the real PlatformServer over stores that must never be reached
	// by a caller who is not a Platform Operator. No IAM client is wired: the
	// guard is the is_operator claim alone (ADR-0049).
	platform, err := notification.NewPlatformServer(notification.QueryDeps{
		Events: neverReadNotificationEvents{t},
		Reads:  neverWriteNotificationReads{t},
		Broker: notification.NewBroker(),
	}, stubEventSender{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	mux, err := newPlatformHTTPMux(platform, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	tests := []struct {
		name    string
		headers map[string]string
		want    int
	}{
		{"without ForwardAuth headers", nil, http.StatusUnauthorized},
		{"by a plain user", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
		{"by a service account that is not a trusted system service", map[string]string{
			forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "sa-1",
		}, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			req := httptest.NewRequest(http.MethodPost, "/paas.notification.v1.NotificationPlatformAdminService/ListNotifications", strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// Assert
			if rec.Code != tc.want {
				t.Fatalf("POST ListNotifications = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestNewPlatformHTTPMuxBindsTrustedServicesToThePlatformAutomationGroup(t *testing.T) {
	// Arrange: ADR-0125 opens these RPCs to platform automation only; another
	// trusted service is refused by the binding policy.
	platform, err := notification.NewPlatformServer(notification.QueryDeps{
		Events: stubEventReader{},
		Reads:  stubReadWriter{},
		Broker: notification.NewBroker(),
	}, stubEventSender{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	mux, err := newPlatformHTTPMux(platform, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	tests := []struct {
		name         string
		serviceName  string
		serviceGroup string
		want         int
	}{
		{"platform automation", "alertmanager-bridge", caller.PlatformAutomation, http.StatusOK},
		{"another trusted service", "iam-admin", "", http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			rec := postPlatformList(mux, map[string]string{
				forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "sa-1",
				forwardauth.HeaderPrincipalTrustedSystemService: "true",
				forwardauth.HeaderPrincipalServiceName:          tc.serviceName,
				forwardauth.HeaderPrincipalServiceGroup:         tc.serviceGroup,
			})

			// Assert
			if rec.Code != tc.want {
				t.Fatalf("POST ListNotifications = %d, want %d (body: %s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestNewPlatformHTTPMuxAdmitsAnOperator(t *testing.T) {
	// Arrange
	platform, err := notification.NewPlatformServer(notification.QueryDeps{
		Events: stubEventReader{},
		Reads:  stubReadWriter{},
		Broker: notification.NewBroker(),
	}, stubEventSender{})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	mux, err := newPlatformHTTPMux(platform, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/paas.notification.v1.NotificationPlatformAdminService/ListNotifications", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(forwardauth.HeaderPrincipalType, "user")
	req.Header.Set(forwardauth.HeaderPrincipalID, "op-1")
	req.Header.Set(forwardauth.HeaderPrincipalOperator, "true")

	// Act
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("POST ListNotifications as an operator = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestNewHTTPMuxDoesNotServeTheIngestService(t *testing.T) {
	// Arrange: ingest is notification-worker's alone
	// (notification-service-design.md 2章), so the query process must not
	// expose a write path.
	mux, err := newHTTPMux(unimplementedNotification)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	rec := post(t, mux, "/paas.notification.v1.NotificationIngestService/PublishEvents")

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST PublishEvents = %d, want 404", rec.Code)
	}
}

// TestListenerPoolMaxConnsReservesOneConnectionForTheListener locks in the
// fix for the "known gap" flagged in
// docs/todo/notification-service-implementation-todo.md Phase 5 (Postgres LISTEN
// connection scaling): notification.NewListener permanently holds one
// pool.Acquire'd connection for its LISTEN session
// (services/notification/listener.go), so without a reservation,
// cfg.DatabaseMaxConns silently overstates query capacity by one connection
// per replica. listenerPoolMaxConns must add poolReservedConnsForListener on
// top of the caller's requested maxConns so DatabaseMaxConns keeps meaning
// "query capacity" and the per-replica Postgres connection budget
// (maxConns+1) stays exact and predictable as replicas scale.
func TestListenerPoolMaxConnsReservesOneConnectionForTheListener(t *testing.T) {
	// Act
	got := listenerPoolMaxConns(4)

	// Assert
	const want = 4 + poolReservedConnsForListener
	if got != want {
		t.Fatalf("listenerPoolMaxConns(4) = %d, want %d (requested query capacity + %d reserved for the Listener's held LISTEN session)",
			got, want, poolReservedConnsForListener)
	}
}

// With a dedicated LISTEN URL the Listener holds its own connection, so the
// query pool keeps exactly DatabaseMaxConns; without one the Listener shares
// the pool and one connection is reserved for it.
func TestQueryPoolMaxConnsReservesTheListenerConnectionOnlyWhenSharingThePool(t *testing.T) {
	tests := []struct {
		name string
		cfg  config
		want int32
	}{
		{"shared pool", config{DatabaseMaxConns: 4}, 4 + poolReservedConnsForListener},
		{"dedicated listen url", config{DatabaseMaxConns: 4, ListenDatabaseURL: testListenDatabaseURL}, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := queryPoolMaxConns(tt.cfg); got != tt.want {
				t.Fatalf("queryPoolMaxConns = %d, want %d", got, tt.want)
			}
		})
	}
}

func listenLocal(t *testing.T) net.Listener {
	t.Helper()
	lis, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	return lis
}

// freeAddr returns a 127.0.0.1 address that was free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	lis := listenLocal(t)
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

func TestRunRejectsMissingConfigBeforeTouchingAnything(t *testing.T) {
	// Arrange
	setEnv(t, nil)

	// Act
	err := run(context.Background(), observability.NewLogger(&bytes.Buffer{}))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_ADMIN_DATABASE_URL") {
		t.Fatalf("run = %v, want a missing NOTIFICATION_ADMIN_DATABASE_URL error", err)
	}
}

func TestRunNeverEchoesTheDatabasePasswordOfAMalformedURL(t *testing.T) {
	// Arrange: startup logs whatever run returns, so a bad
	// NOTIFICATION_ADMIN_DATABASE_URL must not put its password in the error.
	setEnv(t, map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":        "postgres://notification:pgs3cret@host:notaport/db",
		"NOTIFICATION_ADMIN_WORKER_ADDR":         "notification-worker:9097",
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     "https://hydra.internal/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     "notification-client",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": "notification-secret",
	})

	// Act
	err := run(context.Background(), observability.NewLogger(&bytes.Buffer{}))

	// Assert
	if err == nil {
		t.Fatal("run succeeded with a malformed database URL")
	}
	if strings.Contains(err.Error(), "pgs3cret") {
		t.Fatalf("error leaks the database password: %v", err)
	}
}

// Only one test may reach observability.Init in this binary: it installs the
// process-global MeterProvider.
func TestRunServesThenShutsDownCleanly(t *testing.T) {
	// Arrange: a real Postgres, migrated by db/notification.Migrate as run()
	// itself will do again (idempotently) at startup.
	pg := notificationdbtest.NewPostgres(t)
	addr := freeAddr(t)
	platformAddr := freeAddr(t)
	setEnv(t, map[string]string{
		"NOTIFICATION_ADMIN_DATABASE_URL":       pg.Config().ConnString(),
		"NOTIFICATION_ADMIN_HTTP_ADDR":          addr,
		"NOTIFICATION_ADMIN_PLATFORM_HTTP_ADDR": platformAddr,
		// Longer than the 5s net/http takes to treat a connection that never sent a
		// request as idle: with 5s the drain timed out intermittently under -race.
		"NOTIFICATION_ADMIN_SHUTDOWN_TIMEOUT":    "10s",
		"NOTIFICATION_ADMIN_WORKER_ADDR":         freeAddr(t),
		"NOTIFICATION_ADMIN_HYDRA_TOKEN_URL":     "https://hydra.internal/oauth2/token",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_ID":     "notification-client",
		"NOTIFICATION_ADMIN_HYDRA_CLIENT_SECRET": "notification-secret",
		// The platform listener re-verifies the caller's token (ADR-0141); the JWKS is fetched
		// lazily, so an unreachable URL is enough for a process nobody calls.
		"NOTIFICATION_ADMIN_JWKS_URL":     "http://127.0.0.1:1/jwks.json",
		"NOTIFICATION_ADMIN_JWT_ISSUER":   "http://127.0.0.1:1/",
		"NOTIFICATION_ADMIN_JWT_AUDIENCE": "minerva-gateway",
	})
	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, observability.NewLogger(&logs)) }()

	// Act: wait until it serves, then query.
	var status int
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get("http://" + addr + "/metrics"); err == nil {
			_ = resp.Body.Close()
			status = resp.StatusCode
			break
		}
		select {
		case err := <-done:
			t.Fatalf("run returned before serving: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	// The real QueryServer is wired (Phase 5): a call with no ForwardAuth
	// headers fails closed as Unauthenticated (401), proving the RPC reaches
	// QueryServer.ListNotifications rather than 404 (unrouted) or 501
	// (still Unimplemented, Phase 0's placeholder).
	listNotificationsStatus := 0
	if status == http.StatusOK {
		resp, err := http.Post("http://"+addr+"/paas.notification.v1.NotificationService/ListNotifications",
			"application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST ListNotifications: %v", err)
		}
		_ = resp.Body.Close()
		listNotificationsStatus = resp.StatusCode
	}
	// NotificationPlatformAdminService lives on its own internal listener,
	// guarded by the Operator claim; the main listener must not carry it at
	// all.
	platformStatus, publicPlatformStatus := 0, 0
	if status == http.StatusOK {
		const platformPath = "/paas.notification.v1.NotificationPlatformAdminService/ListNotifications"
		resp, err := http.Post("http://"+platformAddr+platformPath, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST ListNotifications (internal listener): %v", err)
		}
		_ = resp.Body.Close()
		platformStatus = resp.StatusCode
		resp, err = http.Post("http://"+addr+platformPath, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST ListNotifications (main listener): %v", err)
		}
		_ = resp.Body.Close()
		publicPlatformStatus = resp.StatusCode
	}
	cancel()

	// Assert
	if status != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", status)
	}
	if listNotificationsStatus != http.StatusUnauthorized {
		t.Errorf("POST ListNotifications = %d, want 401 (wired to the real QueryServer, no ForwardAuth headers)", listNotificationsStatus)
	}
	if platformStatus != http.StatusUnauthorized {
		t.Errorf("POST ListNotifications (platform, internal listener) = %d, want 401 (wired and guarded)", platformStatus)
	}
	if publicPlatformStatus != http.StatusNotFound {
		t.Errorf("POST ListNotifications (platform, main listener) = %d, want 404 (internal-only)", publicPlatformStatus)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v, want nil after a graceful shutdown", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after shutdown was requested")
	}
	if strings.Contains(logs.String(), "notification_test:notification_test@") {
		t.Fatalf("logs leak a connection string: %s", logs.String())
	}
}
