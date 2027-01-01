package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditdbtest "github.com/lon9/minerva/db/audit/dbtest"
	"github.com/lon9/minerva/db/auditch"
	chdbtest "github.com/lon9/minerva/db/auditch/dbtest"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/tokenverify"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	"github.com/lon9/minerva/services/audit"
)

const (
	testIngestAudience = "minerva-audit-ingest"
	testKeyID          = "test-key-1"
)

// testIdP stands in for Hydra: it publishes the JWKS of a fresh RSA key and
// signs tokens with it, so the writer verifies real signatures fetched over
// HTTP exactly as in production.
type testIdP struct {
	t      *testing.T
	key    *rsa.PrivateKey
	server *httptest.Server
}

func newTestIdP(t *testing.T) *testIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	eBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(eBytes, uint64(key.E))
	for len(eBytes) > 1 && eBytes[0] == 0 {
		eBytes = eBytes[1:]
	}
	body, err := json.Marshal(map[string]any{"keys": []any{map[string]any{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": testKeyID,
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(eBytes),
	}}})
	if err != nil {
		t.Fatalf("marshal jwks: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	return &testIdP{t: t, key: key, server: server}
}

func (p *testIdP) jwksURL() string { return p.server.URL }
func (p *testIdP) issuer() string  { return p.server.URL + "/" }

// token signs an ingest token for the trusted system service "iam-admin"
// (ADR-0049 claims nested under "ext"); mutate edits the claims first.
func (p *testIdP) token(mutate func(claims jwt.MapClaims, ext map[string]any)) string {
	p.t.Helper()
	ext := map[string]any{
		"principal_type":         "service_account",
		"principal_id":           "sa-iam-admin",
		"trusted_system_service": true,
		"service_name":           "iam-admin",
	}
	claims := jwt.MapClaims{
		"iss": p.issuer(),
		"aud": []string{testIngestAudience},
		"exp": time.Now().Add(time.Hour).Unix(),
		"ext": ext,
	}
	if mutate != nil {
		mutate(claims, ext)
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = testKeyID
	signed, err := tok.SignedString(p.key)
	if err != nil {
		p.t.Fatalf("sign token: %v", err)
	}
	return signed
}

// withBearer attaches token as the call's Authorization header.
func withBearer(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

// freeAddrs returns n distinct 127.0.0.1 addresses that were free a moment
// ago. Every listener stays open until all addresses are chosen, so the
// addresses cannot collide with each other.
func freeAddrs(t *testing.T, n int) []string {
	t.Helper()
	listeners := make([]net.Listener, n)
	addrs := make([]string, n)
	for i := range listeners {
		lis, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		listeners[i], addrs[i] = lis, lis.Addr().String()
	}
	for _, lis := range listeners {
		_ = lis.Close()
	}
	return addrs
}

// getMetrics scrapes the Prometheus endpoint and returns its body and status.
func getMetrics(addr string) (string, int, error) {
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Get("http://" + addr + "/metrics")
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return string(body), resp.StatusCode, err
}

// While Hydra's JWKS cannot be reached the writer still starts (pkg/tokenverify
// fetches keys in the background so a transient outage does not stop the
// service), but it must fail closed: with no keys it can verify nothing, so
// every call is refused Unauthenticated and none reaches the handler. Senders
// retry Unauthenticated (pkg/auditlog), so nothing is lost once keys arrive.
func TestIngestFailsClosedWhileTheJWKSIsUnreachable(t *testing.T) {
	// Arrange: a token that is genuine except that the writer cannot fetch the
	// key that signed it.
	idp := newTestIdP(t)
	token := idp.token(nil)
	unreachable := freeAddrs(t, 1)[0]
	keysCtx, stopKeys := context.WithCancel(context.Background())
	t.Cleanup(stopKeys)
	verifier, err := tokenverify.NewJWKSVerifier(keysCtx, "http://"+unreachable+"/jwks.json", idp.issuer(), testIngestAudience)
	if err != nil {
		t.Fatalf("NewJWKSVerifier: %v", err)
	}
	handler := &countingIngest{}
	lis := listen(t)
	srv := newGRPCServer(testConfig(), handler, audit.NewIngestAuthInterceptor(verifier, nil, observability.NewLogger(&bytes.Buffer{})))
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	client := dialIngest(t, lis.Addr().String())
	ctx, cancel := context.WithTimeout(withBearer(context.Background(), token), testTimeout)
	defer cancel()

	// Act
	_, err = client.RecordEvents(ctx, &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{{AuditEventId: "E1", SourceService: "iam-admin"}}})

	// Assert
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("RecordEvents = %v, want Unauthenticated", err)
	}
	if got := handler.calls.Load(); got != 0 {
		t.Fatalf("handler ran %d times without verifiable keys, want 0", got)
	}
}

func TestRunRejectsAMissingClickHouseDSNBeforeTouchingAnything(t *testing.T) {
	// Arrange
	setEnv(t, nil)

	// Act
	err := run(context.Background(), observability.NewLogger(&bytes.Buffer{}))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "AUDIT_CLICKHOUSE_DSN") {
		t.Fatalf("run = %v, want a missing AUDIT_CLICKHOUSE_DSN error", err)
	}
}

// Only one test may reach observability.Init in this binary: it installs the
// process-global MeterProvider.
func TestRunServesIngestAndMetricsThenShutsDownCleanly(t *testing.T) {
	// Arrange: a real ClickHouse with the schema migrated first, as the
	// migrate Job does before any writer starts (the runtime DSN names the
	// audit database, which only exists after migration), and the writer's
	// own wiring.
	ch := chdbtest.NewClickHouse(t)
	migrate := ch.Conn(t, chdbtest.MigrateUser, chdbtest.MigratePassword)
	pg := auditdbtest.NewPostgres(t)
	if err := auditch.Apply(context.Background(), migrate, pg); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	addrs := freeAddrs(t, 2)
	grpcAddr, metricsAddr := addrs[0], addrs[1]
	idp := newTestIdP(t)
	setEnv(t, requiredEnv(map[string]string{
		"AUDIT_CLICKHOUSE_DSN":          ch.DSN(chdbtest.RuntimeUser, chdbtest.RuntimePassword),
		"AUDIT_WRITER_DATABASE_URL":     pg.Config().ConnString(),
		"AUDIT_WRITER_JWKS_URL":         idp.jwksURL(),
		"AUDIT_WRITER_JWT_ISSUER":       idp.issuer(),
		"AUDIT_WRITER_GRPC_ADDR":        grpcAddr,
		"AUDIT_WRITER_METRICS_ADDR":     metricsAddr,
		"AUDIT_WRITER_SHUTDOWN_TIMEOUT": "5s",
	}))
	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, observability.NewLogger(&logs)) }()

	// Act: wait until it serves, then talk to both listeners.
	client := dialIngest(t, grpcAddr)
	event := &auditv1.AuditEvent{
		AuditEventId:  "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		ProjectId:     "proj-run-test",
		OccurTime:     timestamppb.Now(),
		ActorType:     auditv1.ActorType_ACTOR_TYPE_USER,
		ActorId:       "user-1",
		Action:        "iam.rolebindings.create",
		ResourceType:  "role_binding",
		Outcome:       auditv1.Outcome_OUTCOME_SUCCESS,
		SourceService: "iam-admin",
	}
	var (
		rpcResp *auditv1.RecordEventsResponse
		rpcErr  error
	)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		callCtx, callCancel := context.WithTimeout(withBearer(context.Background(), idp.token(nil)), 5*time.Second)
		rpcResp, rpcErr = client.RecordEvents(callCtx, &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{event}})
		callCancel()
		if rpcErr == nil {
			break
		}
		// Not being up yet is Unavailable; a refusal by the auth interceptor is
		// permanent, so fail now instead of retrying it for the whole deadline.
		if c := status.Code(rpcErr); c == codes.Unauthenticated || c == codes.PermissionDenied {
			t.Fatalf("RecordEvents with a valid ingest token was refused: %v", rpcErr)
		}
		select {
		case err := <-done:
			t.Fatalf("run returned before serving: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	// The same listener refuses every call that is not a trusted service sending
	// its own events (ADR-0050): nothing but the call above may have been stored.
	forged := &auditv1.AuditEvent{}
	forged.AuditEventId, forged.ProjectId, forged.OccurTime = "01ARZ3NDEKTSV4RRFFQ69G5FAW", event.ProjectId, event.OccurTime
	forged.ActorType, forged.ActorId, forged.Action = event.ActorType, event.ActorId, event.Action
	forged.ResourceType, forged.Outcome, forged.SourceService = event.ResourceType, event.Outcome, "project"
	refusals := []struct {
		name  string
		token string // empty: no Authorization header
		event *auditv1.AuditEvent
		want  codes.Code
	}{
		{"no credentials", "", event, codes.Unauthenticated},
		{"gateway audience", idp.token(func(c jwt.MapClaims, _ map[string]any) { c["aud"] = []string{"minerva-gateway"} }), event, codes.Unauthenticated},
		{"tenant service account", idp.token(func(_ jwt.MapClaims, ext map[string]any) { delete(ext, "trusted_system_service") }), event, codes.PermissionDenied},
		{"forged source_service", idp.token(nil), forged, codes.PermissionDenied},
	}
	for _, r := range refusals {
		callCtx, callCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if r.token != "" {
			callCtx = withBearer(callCtx, r.token)
		}
		_, err := client.RecordEvents(callCtx, &auditv1.RecordEventsRequest{Events: []*auditv1.AuditEvent{r.event}})
		callCancel()
		if status.Code(err) != r.want {
			t.Errorf("%s: RecordEvents = %v, want %v", r.name, err, r.want)
		}
	}
	// Only the one authenticated call may have reached ClickHouse: the batch of a
	// refused call is never handed to the batcher.
	runtime := ch.Conn(t, chdbtest.RuntimeUser, chdbtest.RuntimePassword)
	var stored uint64
	countCtx, countCancel := context.WithTimeout(context.Background(), 5*time.Second)
	countErr := runtime.QueryRow(countCtx, "SELECT count() FROM audit.audit_events WHERE project_id = ?", event.ProjectId).Scan(&stored)
	countCancel()
	if countErr != nil || stored != 1 {
		t.Errorf("stored events for the project = %d (err %v), want exactly the 1 authenticated event", stored, countErr)
	}
	metricsBody, metricsStatus, metricsErr := getMetrics(metricsAddr)
	cancel()

	// Assert
	if rpcErr != nil {
		t.Fatalf("RecordEvents = %v, want the event committed", rpcErr)
	}
	if got := rpcResp.GetResults(); len(got) != 1 || got[0].GetStatus() != auditv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("results = %v, want [ACCEPTED]", got)
	}
	if metricsErr != nil || metricsStatus != http.StatusOK {
		t.Fatalf("GET /metrics = %d, %v, want 200", metricsStatus, metricsErr)
	}
	if !strings.Contains(metricsBody, "minerva_audit_ingest_events_accepted") {
		t.Errorf("/metrics has no minerva_audit_ingest_events_accepted after an accepted event")
	}
	if !strings.Contains(metricsBody, "minerva_audit_ingest_auth_rejected") {
		t.Errorf("/metrics has no minerva_audit_ingest_auth_rejected after refused calls")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run = %v, want nil after a graceful shutdown", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("run did not return after shutdown was requested")
	}
	if strings.Contains(logs.String(), chdbtest.RuntimePassword+"@") {
		t.Fatalf("logs leak the DSN: %s", logs.String())
	}
}
