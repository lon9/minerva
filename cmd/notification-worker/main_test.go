package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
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

	notificationdbtest "github.com/lon9/minerva/db/notification/dbtest"
	"github.com/lon9/minerva/pkg/observability"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
)

const testKeyID = "test-key-1"

// testIdP stands in for Hydra: it publishes the JWKS of a fresh RSA key and
// signs tokens with it, so the worker verifies real signatures fetched over
// HTTP exactly as in production (mirrors cmd/audit-writer's testIdP).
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

// token signs an ingest token for the trusted system service "project"
// (ADR-0049 claims nested under "ext"); mutate edits the claims first.
func (p *testIdP) token(mutate func(claims jwt.MapClaims, ext map[string]any)) string {
	p.t.Helper()
	ext := map[string]any{
		"principal_type":         "service_account",
		"principal_id":           "sa-project",
		"trusted_system_service": true,
		"service_name":           "project",
	}
	claims := jwt.MapClaims{
		"iss": p.issuer(),
		"aud": []string{defaultJWTAudience},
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

func TestRunRejectsMissingConfigBeforeTouchingAnything(t *testing.T) {
	// Arrange
	setEnv(t, nil)

	// Act
	err := run(context.Background(), observability.NewLogger(&bytes.Buffer{}))

	// Assert
	if err == nil || !strings.Contains(err.Error(), "NOTIFICATION_WORKER_DATABASE_URL") {
		t.Fatalf("run = %v, want a missing NOTIFICATION_WORKER_DATABASE_URL error", err)
	}
}

func TestRunNeverEchoesTheDatabasePasswordOfAMalformedURL(t *testing.T) {
	// Arrange: startup logs whatever run returns, so a bad
	// NOTIFICATION_WORKER_DATABASE_URL must not put its password in the error.
	idp := newTestIdP(t)
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": "postgres://notification:pgs3cret@host:notaport/db",
		"NOTIFICATION_WORKER_JWKS_URL":     idp.jwksURL(),
		"NOTIFICATION_WORKER_JWT_ISSUER":   idp.issuer(),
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
	// Arrange: a real Postgres, migrated by db/notification/dbtest exactly as
	// notification-admin would have migrated it in a real deployment (the
	// worker itself never migrates), and a real JWKS the worker verifies
	// signatures against over HTTP.
	pg := notificationdbtest.NewPostgres(t)
	idp := newTestIdP(t)
	grpcAddr := freeAddr(t)
	metricsAddr := freeAddr(t)
	setEnv(t, map[string]string{
		"NOTIFICATION_WORKER_DATABASE_URL": pg.Config().ConnString(),
		"NOTIFICATION_WORKER_JWKS_URL":     idp.jwksURL(),
		"NOTIFICATION_WORKER_JWT_ISSUER":   idp.issuer(),
		// ServiceOperatorService's listener re-verifies the caller's token against the gateway
		// audience (ADR-0141); this test never calls it, so any reachable settings will do.
		"NOTIFICATION_WORKER_SERVICE_OPERATOR_JWKS_URL":     idp.jwksURL(),
		"NOTIFICATION_WORKER_SERVICE_OPERATOR_JWT_ISSUER":   idp.issuer(),
		"NOTIFICATION_WORKER_SERVICE_OPERATOR_JWT_AUDIENCE": "minerva-gateway",
		"NOTIFICATION_WORKER_GRPC_ADDR":                     grpcAddr,
		"NOTIFICATION_WORKER_METRICS_ADDR":                  metricsAddr,
		"NOTIFICATION_WORKER_SHUTDOWN_TIMEOUT":              "5s",
	})
	ctx, cancel := context.WithCancel(context.Background())
	var logs bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, observability.NewLogger(&logs)) }()

	// Act: wait until the ingest port accepts calls, then call it with a
	// valid ingest token.
	client := notificationv1.NewNotificationIngestServiceClient(dial(t, grpcAddr))
	event := &notificationv1.NotificationEvent{
		NotificationEventId: "01ARZ3NDEKTSV4RRFFQ69G5FAV",
		EventType:           "project.created",
		Scope:               notificationv1.Scope_SCOPE_GLOBAL,
		Severity:            notificationv1.Severity_SEVERITY_INFO,
		OccurTime:           timestamppb.Now(),
	}
	var (
		resp       *notificationv1.PublishEventsResponse
		publishErr error
	)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		callCtx, callCancel := context.WithTimeout(withBearer(context.Background(), idp.token(nil)), 5*time.Second)
		resp, publishErr = client.PublishEvents(callCtx, &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{event}})
		callCancel()
		if publishErr == nil {
			break
		}
		// Not being up yet is Unavailable; a refusal by the auth interceptor is
		// permanent, so fail now instead of retrying it for the whole deadline.
		if c := status.Code(publishErr); c == codes.Unauthenticated || c == codes.PermissionDenied {
			t.Fatalf("PublishEvents with a valid ingest token was refused: %v", publishErr)
		}
		select {
		case err := <-done:
			t.Fatalf("run returned before serving: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	if publishErr != nil {
		t.Fatalf("PublishEvents: %v", publishErr)
	}
	if len(resp.GetResults()) != 1 || resp.Results[0].Status != notificationv1.EventStatus_EVENT_STATUS_ACCEPTED {
		t.Fatalf("Results = %+v, want one ACCEPTED result", resp.GetResults())
	}

	// The same listener refuses every call without a valid trusted-service
	// ingest token (ADR-0050 reused).
	refusals := []struct {
		name  string
		token string // empty: no Authorization header
		want  codes.Code
	}{
		{"no credentials", "", codes.Unauthenticated},
		{"gateway audience", idp.token(func(c jwt.MapClaims, _ map[string]any) { c["aud"] = []string{"minerva-gateway"} }), codes.Unauthenticated},
		{"tenant service account", idp.token(func(_ jwt.MapClaims, ext map[string]any) { delete(ext, "trusted_system_service") }), codes.PermissionDenied},
	}
	for _, r := range refusals {
		callCtx, callCancel := context.WithTimeout(context.Background(), 5*time.Second)
		if r.token != "" {
			callCtx = withBearer(callCtx, r.token)
		}
		_, err := client.PublishEvents(callCtx, &notificationv1.PublishEventsRequest{Events: []*notificationv1.NotificationEvent{event}})
		callCancel()
		if status.Code(err) != r.want {
			t.Errorf("%s: PublishEvents = %v, want %v", r.name, err, r.want)
		}
	}

	cancel()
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
