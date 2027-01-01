package e2e

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/tokenverify"
	auditv1 "github.com/lon9/minerva/proto/paas/audit/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/audit"
)

const (
	// auditSenderServiceName is the name Operators register Project Service
	// under (docs/guides/RUNBOOK.md); the writer matches source_service against it.
	auditSenderServiceName = "project"

	// auditSettleTimeout bounds how long a test waits for a sender's queue to
	// drain. Events a writer refuses are resent forever, so a refusal shows up as
	// this timeout expiring with events still unaccounted for.
	auditSettleTimeout = 3 * time.Second
)

// auditEventStore is the writer's storage stand-in: ClickHouse and the batcher
// have their own integration tests, this e2e is about who may write.
type auditEventStore struct {
	mu     sync.Mutex
	stored []auditchrepo.Event
}

func (s *auditEventStore) Submit(_ context.Context, events []auditchrepo.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stored = append(s.stored, events...)
	return nil
}

func (s *auditEventStore) snapshot() []auditchrepo.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]auditchrepo.Event(nil), s.stored...)
}

type auditFixedClass string

func (c auditFixedClass) Resolve(context.Context, string) string { return string(c) }

type auditAllowAll struct{}

func (auditAllowAll) Allow(string, int) bool { return true }

// startAuditWriter serves the real ingest handler behind the real auth
// interceptor (the way cmd/audit-writer assembles them), with tokens verified
// against the harness's Hydra for the ingest audience only.
func startAuditWriter(t *testing.T, h *platformStatusHarness) (addr string, store *auditEventStore) {
	t.Helper()
	verifier, err := tokenverify.NewJWKSVerifier(context.Background(), h.hydra.PublicBaseURL+"/.well-known/jwks.json", h.hydra.Issuer, auditlog.IngestAudience)
	if err != nil {
		t.Fatalf("build writer verifier: %v", err)
	}
	store = &auditEventStore{}
	ingest := audit.NewIngestServer(audit.IngestDeps{
		Submitter: store,
		Retention: auditFixedClass("90d"),
		Limiter:   auditAllowAll{},
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer(grpc.ChainUnaryInterceptor(audit.NewIngestAuthInterceptor(verifier, nil, nil)))
	auditv1.RegisterAuditIngestServiceServer(srv, ingest)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	return lis.Addr().String(), store
}

// dialAuditSender builds a sender the way cmd/project-admin does: the ingest
// credentials from its Hydra client, sent as source_service.
func dialAuditSender(t *testing.T, h *platformStatusHarness, writerAddr, sourceService, clientID, clientSecret string) *auditlog.Client {
	t.Helper()
	client, err := auditlog.Dial(writerAddr,
		auditlog.Config{
			SourceService:  sourceService,
			FlushInterval:  10 * time.Millisecond,
			RequestTimeout: 2 * time.Second,
			BackoffInitial: 20 * time.Millisecond,
			BackoffMax:     100 * time.Millisecond,
		},
		grpc.WithPerRPCCredentials(auditlog.NewIngestCredentials(context.Background(), h.hydra.PublicBaseURL+"/oauth2/token", clientID, clientSecret)),
	)
	if err != nil {
		t.Fatalf("auditlog.Dial: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = client.Shutdown(ctx)
	})
	return client
}

func recordProjectCreated(client *auditlog.Client) {
	client.Record(context.Background(), auditlog.Event{
		ProjectID: "proj-1", ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "project.projects.create", ResourceType: "project", ResourceID: "proj-1",
		Outcome: auditlog.OutcomeSuccess, Metadata: `{"name":"my-app"}`,
	})
}

// flushWithin reports whether the sender's queue drained (every event
// accepted or rejected by the writer) within auditSettleTimeout.
func flushWithin(client *auditlog.Client) error {
	ctx, cancel := context.WithTimeout(context.Background(), auditSettleTimeout)
	defer cancel()
	return client.Flush(ctx)
}

// TestAuditIngestSender_WriterAcceptsOnlyTheRegisteredIdentity runs the sender
// library end to end (ADR-0050): real Hydra tokens, the real auth interceptor
// and ingest handler. A registered trusted service's events are stored under its
// name; a tenant service account with the same name, and a trusted service
// claiming another service's name, are refused and stored nothing.
func TestAuditIngestSender_WriterAcceptsOnlyTheRegisteredIdentity(t *testing.T) {
	h := startPlatformStatusHarness(t)
	ctx := context.Background()
	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken

	trustedID, trustedClientID, trustedSecret := h.createServiceAccount(t, "project-service")
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: trustedID, ServiceName: auditSenderServiceName,
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	// A tenant can name its own service account exactly like the trusted one.
	_, tenantClientID, tenantSecret := h.createServiceAccount(t, auditSenderServiceName)
	writerAddr, store := startAuditWriter(t, h)

	t.Run("registered service is accepted and stored under its own name", func(t *testing.T) {
		// Arrange
		sender := dialAuditSender(t, h, writerAddr, auditSenderServiceName, trustedClientID, trustedSecret)

		// Act
		recordProjectCreated(sender)
		err := flushWithin(sender)

		// Assert
		if err != nil {
			t.Fatalf("the registered service's event was not accepted by the writer: %v", err)
		}
		stored := store.snapshot()
		if len(stored) != 1 {
			t.Fatalf("stored %d events, want 1", len(stored))
		}
		if got := stored[0]; got.SourceService != auditSenderServiceName || got.ProjectID != "proj-1" || got.Action != "project.projects.create" || got.Outcome != "success" {
			t.Errorf("stored %+v, want project.projects.create by %q on proj-1", got, auditSenderServiceName)
		}
	})

	t.Run("tenant service account with the same name is refused", func(t *testing.T) {
		// Arrange: Hydra will not issue it the ingest audience at all.
		before := len(store.snapshot())
		sender := dialAuditSender(t, h, writerAddr, auditSenderServiceName, tenantClientID, tenantSecret)

		// Act
		recordProjectCreated(sender)
		err := flushWithin(sender)

		// Assert
		if err == nil {
			t.Error("a tenant service account's event was accepted")
		}
		if after := len(store.snapshot()); after != before {
			t.Errorf("writer stored %d new events from a tenant service account, want 0", after-before)
		}
	})

	t.Run("trusted service claiming another service's name is refused", func(t *testing.T) {
		// Arrange: valid credentials, but source_service differs from the token's
		// service_name, so the writer refuses the whole request.
		before := len(store.snapshot())
		sender := dialAuditSender(t, h, writerAddr, "iam", trustedClientID, trustedSecret)

		// Act
		recordProjectCreated(sender)
		err := flushWithin(sender)

		// Assert
		if err == nil {
			t.Error("an event under a forged source_service was accepted")
		}
		if after := len(store.snapshot()); after != before {
			t.Errorf("writer stored %d new events under a forged source_service, want 0", after-before)
		}
	})
}

// iamAdminAuditSourceService is the service_name cmd/iam-admin registers its
// own trusted ServiceAccount under (IAM_ADMIN_AUDIT_SOURCE_SERVICE's default,
// docs/guides/RUNBOOK.md "Adding an ingest sender") - the writer matches
// source_service against exactly this.
const iamAdminAuditSourceService = "iam"

// TestAuditIngestSender_ConnectWiresIAMAdminTheWayItRunsInProduction closes
// the one remaining gap docs/todo/audit-log-implementation-todo.md Phase 6 flags
// for the source wiring item ("IAM Adminのe2e"): every other case in this file
// exercises auditlog.Dial/NewIngestCredentials directly, but cmd/iam-admin's
// newAuditRecorder (like cmd/project-admin's) calls auditlog.Connect with a
// SenderConfig whose TokenURL is derived from HydraPublicURL rather than
// passed as a raw client_credentials grant. This test runs that exact
// function against the real ingest handler and auth interceptor, registered
// under IAM Admin's own service name ("iam", not "project"), so a mistake in
// Connect's plumbing (e.g. the wrong TokenURL shape) would fail here even
// though it can never show up in the Dial-based cases above.
func TestAuditIngestSender_ConnectWiresIAMAdminTheWayItRunsInProduction(t *testing.T) {
	h := startPlatformStatusHarness(t)
	ctx := context.Background()
	operatorToken := driveLoginFlowTokens(t, h.hydra, h.iamAdminBaseURL, "openid").AccessToken

	trustedID, clientID, clientSecret := h.createServiceAccount(t, "iam-admin")
	if _, err := h.platform.RegisterTrustedSystemService(connecttest.ClientRequest(ctx, bearer(&iamv1.RegisterTrustedSystemServiceRequest{
		ServiceAccountId: trustedID, ServiceName: iamAdminAuditSourceService,
	}, operatorToken))); err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	writerAddr, store := startAuditWriter(t, h)

	recorder, shutdown, err := auditlog.Connect(ctx, auditlog.SenderConfig{
		WriterAddr:    writerAddr,
		SourceService: iamAdminAuditSourceService,
		TokenURL:      h.hydra.PublicBaseURL + "/oauth2/token",
		ClientID:      clientID,
		ClientSecret:  clientSecret,
	})
	if err != nil {
		t.Fatalf("auditlog.Connect: %v", err)
	}

	recorder.Record(ctx, auditlog.Event{
		ProjectID: e2eProjectID, ActorType: auditlog.ActorUser, ActorID: "user-1",
		Action: "iam.serviceaccounts.create", ResourceType: "service_account", ResourceID: "sa-1",
		Outcome: auditlog.OutcomeSuccess,
	})

	shutdownCtx, cancel := context.WithTimeout(context.Background(), auditSettleTimeout)
	defer cancel()
	if err := shutdown(shutdownCtx); err != nil {
		t.Fatalf("shutdown (draining the queue): %v", err)
	}

	stored := store.snapshot()
	if len(stored) != 1 {
		t.Fatalf("stored %d events, want 1", len(stored))
	}
	if got := stored[0]; got.SourceService != iamAdminAuditSourceService || got.ProjectID != e2eProjectID || got.Action != "iam.serviceaccounts.create" {
		t.Errorf("stored %+v, want iam.serviceaccounts.create by %q on %s", got, iamAdminAuditSourceService, e2eProjectID)
	}
}
