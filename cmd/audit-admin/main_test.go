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

	"google.golang.org/grpc"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditch"
	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/audit"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// unimplementedAudit serves nothing: for tests that only exercise routing.
var unimplementedAudit = auditv1connect.UnimplementedAuditServiceHandler{}

// denyAllChecker denies every CheckPermission, so a request that reaches the
// data layer through it is a bug.
type denyAllChecker struct{}

func (denyAllChecker) CheckPermission(context.Context, *iamv1.CheckPermissionRequest, ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	return &iamv1.CheckPermissionResponse{Allowed: false}, nil
}

// neverReadEvents fails the test if a query reaches the event store.
type neverReadEvents struct{ t *testing.T }

func (n neverReadEvents) List(context.Context, auditchrepo.ListFilter) (auditchrepo.Page, error) {
	n.t.Error("List reached the event store")
	return auditchrepo.Page{}, nil
}

func (n neverReadEvents) Get(context.Context, string, string) (auditchrepo.Event, error) {
	n.t.Error("Get reached the event store")
	return auditchrepo.Event{}, nil
}

// neverTouchPolicies fails the test if a request reaches the policy store.
type neverTouchPolicies struct{ t *testing.T }

func (n neverTouchPolicies) Get(context.Context, string) (auditrepo.RetentionPolicy, error) {
	n.t.Error("Get reached the policy store")
	return auditrepo.RetentionPolicy{}, nil
}

func (n neverTouchPolicies) Upsert(context.Context, auditrepo.RetentionPolicy, auditrepo.RetentionPolicy) (auditrepo.RetentionPolicy, error) {
	n.t.Error("Upsert reached the policy store")
	return auditrepo.RetentionPolicy{}, nil
}

func post(t *testing.T, mux http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// postAsOperator is post with a Platform Operator principal: the binding
// interceptor rejects a request with no principal (401) before it reaches the
// handler, so routing tests need an identity to get that far.
func postAsOperator(t *testing.T, mux http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(forwardauth.HeaderPrincipalType, "user")
	req.Header.Set(forwardauth.HeaderPrincipalID, "op")
	req.Header.Set(forwardauth.HeaderPrincipalOperator, "true")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestNewHTTPMuxServesMetrics(t *testing.T) {
	// Arrange
	mux, err := newHTTPMux(unimplementedAudit)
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

func TestNewHTTPMuxRoutesAuditServiceToTheHandlerItIsGiven(t *testing.T) {
	// Arrange
	mux, err := newHTTPMux(unimplementedAudit)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	rec := post(t, mux, "/paas.audit.v1.AuditService/ListAuditEvents")

	// Assert: Connect maps Unimplemented to 501, distinct from an unrouted 404.
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("POST ListAuditEvents = %d, want 501", rec.Code)
	}
}

func TestNewHTTPMuxGuardsTheQueryRPCsWithAuthentication(t *testing.T) {
	// Arrange: the real QueryServer over an event store that must never be read.
	handler, err := audit.NewQueryServer(audit.QueryDeps{
		Events:   neverReadEvents{t},
		Policies: neverTouchPolicies{t},
		Authz:    denyAllChecker{},
	})
	if err != nil {
		t.Fatalf("NewQueryServer: %v", err)
	}
	mux, err := newHTTPMux(handler)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}
	body := `{"projectId":"proj-1","auditEventId":"01J00000000000000000000001"}`
	tests := []struct {
		name    string
		path    string
		headers map[string]string
		want    int
	}{
		{"list without ForwardAuth headers", "ListAuditEvents", nil, http.StatusUnauthorized},
		{"get without ForwardAuth headers", "GetAuditEvent", nil, http.StatusUnauthorized},
		{"list by a caller without audit.read", "ListAuditEvents", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
		{"get by a caller without audit.read", "GetAuditEvent", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
		{"get retention policy without ForwardAuth headers", "GetRetentionPolicy", nil, http.StatusUnauthorized},
		{"update retention policy without ForwardAuth headers", "UpdateRetentionPolicy", nil, http.StatusUnauthorized},
		{"get retention policy by a caller without audit.retentionpolicies.read", "GetRetentionPolicy", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
		{"update retention policy by a caller without audit.retentionpolicies.update", "UpdateRetentionPolicy", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			req := httptest.NewRequest(http.MethodPost, "/paas.audit.v1.AuditService/"+tc.path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// Assert
			if rec.Code != tc.want {
				t.Fatalf("POST %s = %d, want %d (body: %s)", tc.path, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestNewHTTPMuxDoesNotServeTheIngestService(t *testing.T) {
	// Arrange: ingest is audit-writer's alone (audit-log-design.md 2章), so the
	// query process must not expose a write path.
	mux, err := newHTTPMux(unimplementedAudit)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	rec := post(t, mux, "/paas.audit.v1.AuditIngestService/RecordEvents")

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST RecordEvents = %d, want 404", rec.Code)
	}
}

func TestNewHTTPMuxDoesNotServeThePlatformService(t *testing.T) {
	// Arrange: AuditPlatformAdminService is Operator-only and internal-only
	// (audit-log-design.md 3.4節). The listener behind the public Traefik
	// entrypoint must not carry it even by accident.
	mux, err := newHTTPMux(unimplementedAudit)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	list := post(t, mux, "/paas.audit.v1.AuditPlatformAdminService/ListPlatformAuditEvents")
	get := post(t, mux, "/paas.audit.v1.AuditPlatformAdminService/GetPlatformAuditEvent")

	// Assert
	if list.Code != http.StatusNotFound || get.Code != http.StatusNotFound {
		t.Fatalf("public mux: List = %d, Get = %d, want 404 for both", list.Code, get.Code)
	}
}

// unimplementedPlatform serves nothing: for tests that only exercise routing.
var unimplementedPlatform = auditv1connect.UnimplementedAuditPlatformAdminServiceHandler{}

// unimplementedServiceOperator serves nothing: for tests that only exercise routing.
var unimplementedServiceOperator = serviceoperatorv1connect.UnimplementedServiceOperatorServiceHandler{}

const describeCatalogPath = "/paas.serviceoperator.v1.ServiceOperatorService/DescribeCatalog"

func TestNewPlatformHTTPMuxRoutesServiceOperatorServiceToTheHandlerItIsGiven(t *testing.T) {
	// Arrange
	mux, err := newPlatformHTTPMux(unimplementedPlatform, unimplementedServiceOperator, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}

	// Act
	rec := postAsOperator(t, mux, describeCatalogPath)

	// Assert: Connect maps Unimplemented to 501, distinct from an unrouted 404.
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("DescribeCatalog = %d, want 501 (routed to the given handler)", rec.Code)
	}
}

func TestNewPlatformHTTPMuxGuardsDescribeCatalogWithThePlatformStatusClaim(t *testing.T) {
	// Arrange: the real handler, so the guard itself is under test.
	mux, err := newPlatformHTTPMux(unimplementedPlatform, audit.NewServiceOperatorServer(nil, nil), noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	tests := []struct {
		name     string
		headers  map[string]string
		wantCode int
	}{
		{"no principal headers", nil, http.StatusUnauthorized},
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "u1"}, http.StatusForbidden},
		{"operator", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "op", forwardauth.HeaderPrincipalOperator: "true"}, http.StatusOK},
		{"trusted system service iam", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "iam", forwardauth.HeaderPrincipalTrustedSystemService: "true", forwardauth.HeaderPrincipalServiceName: "iam"}, http.StatusOK},
		{"trusted system service that is not iam", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "other", forwardauth.HeaderPrincipalTrustedSystemService: "true", forwardauth.HeaderPrincipalServiceName: "storage"}, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			req := httptest.NewRequest(http.MethodPost, describeCatalogPath, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// Assert
			if rec.Code != tc.wantCode {
				t.Fatalf("DescribeCatalog = %d (%s), want %d", rec.Code, rec.Body.String(), tc.wantCode)
			}
			if tc.wantCode == http.StatusOK && !strings.Contains(rec.Body.String(), audit.PermissionAuditRead) {
				t.Fatalf("body %q does not list %q", rec.Body.String(), audit.PermissionAuditRead)
			}
		})
	}
}

func TestNewHTTPMuxDoesNotServeTheServiceOperatorService(t *testing.T) {
	// Arrange: ADR-0029 - the catalog surface must never sit on the listener
	// behind the public Traefik entrypoint.
	mux, err := newHTTPMux(unimplementedAudit)
	if err != nil {
		t.Fatalf("newHTTPMux: %v", err)
	}

	// Act
	rec := post(t, mux, describeCatalogPath)

	// Assert
	if rec.Code != http.StatusNotFound {
		t.Fatalf("DescribeCatalog on the public mux = %d, want 404", rec.Code)
	}
}

func TestNewPlatformHTTPMuxRoutesTheRPCsToTheHandlerItIsGiven(t *testing.T) {
	// Arrange
	mux, err := newPlatformHTTPMux(unimplementedPlatform, unimplementedServiceOperator, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}

	// Act
	list := postAsOperator(t, mux, "/paas.audit.v1.AuditPlatformAdminService/ListPlatformAuditEvents")
	get := postAsOperator(t, mux, "/paas.audit.v1.AuditPlatformAdminService/GetPlatformAuditEvent")

	// Assert: Connect maps Unimplemented to 501, distinct from an unrouted 404.
	if list.Code != http.StatusNotImplemented || get.Code != http.StatusNotImplemented {
		t.Fatalf("platform mux: List = %d, Get = %d, want 501 for both", list.Code, get.Code)
	}
}

func TestNewPlatformHTTPMuxServesNothingButThePlatformService(t *testing.T) {
	// Arrange: the internal listener is a narrow surface: no tenant API, no
	// ingest, and no metrics scrape endpoint (that stays on the main listener).
	mux, err := newPlatformHTTPMux(unimplementedPlatform, unimplementedServiceOperator, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	tests := []struct{ name, method, path string }{
		{"tenant list", http.MethodPost, "/paas.audit.v1.AuditService/ListAuditEvents"},
		{"tenant retention update", http.MethodPost, "/paas.audit.v1.AuditService/UpdateRetentionPolicy"},
		{"ingest", http.MethodPost, "/paas.audit.v1.AuditIngestService/RecordEvents"},
		{"metrics", http.MethodGet, "/metrics"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// Assert
			if rec.Code != http.StatusNotFound {
				t.Fatalf("%s %s = %d, want 404", tc.method, tc.path, rec.Code)
			}
		})
	}
}

// recordingEvents is an event store that serves an empty page and remembers
// the project it was asked about.
type recordingEvents struct{ gotProject string }

func (r *recordingEvents) List(_ context.Context, f auditchrepo.ListFilter) (auditchrepo.Page, error) {
	r.gotProject = f.ProjectID
	return auditchrepo.Page{}, nil
}

func (r *recordingEvents) Get(context.Context, string, string) (auditchrepo.Event, error) {
	return auditchrepo.Event{}, auditchrepo.ErrNotFound
}

func TestNewPlatformHTTPMuxGuardsTheRPCsWithTheOperatorClaim(t *testing.T) {
	// Arrange: the real PlatformServer over an event store that must never be
	// read by a caller who is not a Platform Operator. No IAM client is wired:
	// the guard is the is_operator claim alone (ADR-0049).
	platform, err := audit.NewPlatformServer(audit.PlatformDeps{
		Events:            neverReadEvents{t},
		InternalProjectID: "00000000-0000-0000-0000-000000000000",
	})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	mux, err := newPlatformHTTPMux(platform, unimplementedServiceOperator, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	body := `{"auditEventId":"01J00000000000000000000001"}`
	tests := []struct {
		name    string
		path    string
		headers map[string]string
		want    int
	}{
		{"list without ForwardAuth headers", "ListPlatformAuditEvents", nil, http.StatusUnauthorized},
		{"get without ForwardAuth headers", "GetPlatformAuditEvent", nil, http.StatusUnauthorized},
		{"list by a plain user", "ListPlatformAuditEvents", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
		{"get by a plain user", "GetPlatformAuditEvent", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1",
		}, http.StatusForbidden},
		{"list by a service account that is not a trusted system service", "ListPlatformAuditEvents", map[string]string{
			forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "sa-1",
		}, http.StatusForbidden},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Act
			req := httptest.NewRequest(http.MethodPost, "/paas.audit.v1.AuditPlatformAdminService/"+tc.path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			// Assert
			if rec.Code != tc.want {
				t.Fatalf("POST %s = %d, want %d (body: %s)", tc.path, rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestNewPlatformHTTPMuxAdmitsAnOperatorAndPinsTheInternalProject(t *testing.T) {
	// Arrange
	const internalProject = "00000000-0000-0000-0000-000000000000"
	events := &recordingEvents{}
	platform, err := audit.NewPlatformServer(audit.PlatformDeps{Events: events, InternalProjectID: internalProject})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	mux, err := newPlatformHTTPMux(platform, unimplementedServiceOperator, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	// A project_id in the body is not a field of the request: it must not be
	// able to redirect the query to a tenant.
	req := httptest.NewRequest(http.MethodPost, "/paas.audit.v1.AuditPlatformAdminService/ListPlatformAuditEvents",
		strings.NewReader(`{"projectId":"tenant-proj"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(forwardauth.HeaderPrincipalType, "user")
	req.Header.Set(forwardauth.HeaderPrincipalID, "op-1")
	req.Header.Set(forwardauth.HeaderPrincipalOperator, "true")
	rec := httptest.NewRecorder()

	// Act
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("POST ListPlatformAuditEvents as an operator = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if events.gotProject != internalProject {
		t.Errorf("queried project = %q, want the internal project %q", events.gotProject, internalProject)
	}
}

func TestNewPlatformHTTPMuxAdmitsATrustedSystemServiceAndPinsTheInternalProject(t *testing.T) {
	// Arrange: platform automation drives the SDK as a trusted service account
	const internalProject = "00000000-0000-0000-0000-000000000000"
	events := &recordingEvents{}
	platform, err := audit.NewPlatformServer(audit.PlatformDeps{Events: events, InternalProjectID: internalProject})
	if err != nil {
		t.Fatalf("NewPlatformServer: %v", err)
	}
	mux, err := newPlatformHTTPMux(platform, unimplementedServiceOperator, noReverify)
	if err != nil {
		t.Fatalf("newPlatformHTTPMux: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/paas.audit.v1.AuditPlatformAdminService/ListPlatformAuditEvents",
		strings.NewReader(`{"projectId":"tenant-proj"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(forwardauth.HeaderPrincipalType, "service_account")
	req.Header.Set(forwardauth.HeaderPrincipalID, "sa-1")
	req.Header.Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	req.Header.Set(forwardauth.HeaderPrincipalServiceGroup, caller.PlatformAutomation)
	rec := httptest.NewRecorder()

	// Act
	mux.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusOK {
		t.Fatalf("POST ListPlatformAuditEvents as a trusted system service = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if events.gotProject != internalProject {
		t.Errorf("queried project = %q, want the internal project %q", events.gotProject, internalProject)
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

func TestRunRejectsMissingConfigBeforeTouchingAnything(t *testing.T) {
	// Arrange
	setEnv(t, nil)

	// Act
	err := run(context.Background(), observability.NewLogger(&bytes.Buffer{}))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_ADMIN_DATABASE_URL") {
		t.Fatalf("run = %v, want a missing AUDIT_ADMIN_DATABASE_URL error", err)
	}
}

func TestRunNeverEchoesTheDatabasePasswordOfAMalformedURL(t *testing.T) {
	// Arrange: startup logs whatever run returns, so a bad AUDIT_ADMIN_DATABASE_URL
	// must not put its password in the error.
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL": "postgres://audit:pgs3cret@host:notaport/db",
		"AUDIT_CLICKHOUSE_DSN":     testDSN,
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
	// Arrange: real Postgres (metadata) and ClickHouse (events), with the
	// ClickHouse schema migrated first as the migrate Job does before start.
	pg := auditdbtest.NewPostgres(t)
	ch := chdbtest.NewClickHouse(t)
	if err := auditch.Apply(context.Background(), ch.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword), pg); err != nil {
		t.Fatalf("apply clickhouse migrations: %v", err)
	}
	addr := freeAddr(t)
	platformAddr := freeAddr(t)
	setEnv(t, map[string]string{
		"AUDIT_ADMIN_DATABASE_URL":       pg.Config().ConnString(),
		"AUDIT_CLICKHOUSE_DSN":           ch.DSN(chdbtest.RuntimeUser, chdbtest.RuntimePassword),
		"AUDIT_ADMIN_HTTP_ADDR":          addr,
		"AUDIT_ADMIN_PLATFORM_HTTP_ADDR": platformAddr,
		// More than 5s: http.Server.Shutdown waits that long before it closes a connection that
		// never sent a request, and the polling client below can leave one behind.
		"AUDIT_ADMIN_SHUTDOWN_TIMEOUT": "10s",
		// The platform listener re-verifies the caller's token (ADR-0141); the JWKS is fetched
		// lazily, so an unreachable URL is enough for a process nobody calls.
		"AUDIT_ADMIN_JWKS_URL":     "http://127.0.0.1:1/jwks.json",
		"AUDIT_ADMIN_JWT_ISSUER":   "http://127.0.0.1:1/",
		"AUDIT_ADMIN_JWT_AUDIENCE": "minerva-gateway",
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
	// The retention RPCs are wired to the real Postgres-backed store: an
	// unauthenticated call must hit the guard (401), not Unimplemented.
	retentionStatus := 0
	if status == http.StatusOK {
		resp, err := http.Post("http://"+addr+"/paas.audit.v1.AuditService/GetRetentionPolicy",
			"application/json", strings.NewReader(`{"projectId":"proj-1"}`))
		if err != nil {
			t.Fatalf("POST GetRetentionPolicy: %v", err)
		}
		_ = resp.Body.Close()
		retentionStatus = resp.StatusCode
	}
	// AuditPlatformAdminService lives on its own internal listener, guarded by the
	// Operator claim; the main listener must not carry it at all.
	platformStatus, publicPlatformStatus := 0, 0
	if status == http.StatusOK {
		const platformPath = "/paas.audit.v1.AuditPlatformAdminService/ListPlatformAuditEvents"
		resp, err := http.Post("http://"+platformAddr+platformPath, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST ListPlatformAuditEvents (internal listener): %v", err)
		}
		_ = resp.Body.Close()
		platformStatus = resp.StatusCode
		resp, err = http.Post("http://"+addr+platformPath, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST ListPlatformAuditEvents (main listener): %v", err)
		}
		_ = resp.Body.Close()
		publicPlatformStatus = resp.StatusCode
	}
	cancel()

	// Assert
	if status != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", status)
	}
	if retentionStatus != http.StatusUnauthorized {
		t.Errorf("POST GetRetentionPolicy without ForwardAuth = %d, want 401 (wired and guarded)", retentionStatus)
	}
	if platformStatus != http.StatusUnauthorized {
		t.Errorf("POST ListPlatformAuditEvents without ForwardAuth = %d, want 401 (wired and guarded)", platformStatus)
	}
	if publicPlatformStatus != http.StatusNotFound {
		t.Errorf("POST ListPlatformAuditEvents on the main listener = %d, want 404 (internal-only)", publicPlatformStatus)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v, want nil after a graceful shutdown", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("run did not return after shutdown was requested")
	}
	for _, secret := range []string{chdbtest.RuntimePassword + "@", "audit:audit@"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("logs leak a connection string: %s", logs.String())
		}
	}
}

// freeAddr returns a 127.0.0.1 address that was free a moment ago.
func freeAddr(t *testing.T) string {
	t.Helper()
	lis := listenLocal(t)
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

func TestNewBucketVerifierReturnsANilInterfaceWhenArchiveIsNotConfigured(t *testing.T) {
	// Arrange
	logger := observability.NewLogger(&bytes.Buffer{})

	// Act
	v, err := newBucketVerifier(context.Background(), logger, archiveConfig{})

	// Assert: QueryServer refuses to enable archive only if Buckets == nil, so a
	// typed nil would slip past that check and panic on use.
	if err != nil {
		t.Fatalf("newBucketVerifier: %v", err)
	}
	if v != nil {
		t.Fatalf("verifier = %#v, want a nil interface", v)
	}
}

func TestNewBucketVerifierBuildsAVerifierWhenArchiveIsConfigured(t *testing.T) {
	// Arrange
	logger := observability.NewLogger(&bytes.Buffer{})
	cfg := archiveConfig{
		StorageAddr: "localhost:1", IAMPlatformAdminAddr: "localhost:2",
		HydraTokenURL: "http://localhost:3/oauth2/token", HydraClientID: "audit-log-service", HydraClientSecret: "s3cret",
	}

	// Act: grpc.NewClient dials lazily, so nothing is contacted here.
	v, err := newBucketVerifier(context.Background(), logger, cfg)

	// Assert
	if err != nil {
		t.Fatalf("newBucketVerifier: %v", err)
	}
	if v == nil {
		t.Fatal("verifier = nil, want a Storage-backed verifier")
	}
}
