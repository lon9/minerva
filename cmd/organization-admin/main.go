// Command organization-admin is Organization Service's process entrypoint
// (organization-service-design.md 2章): a single low-frequency CRUD process
// serving the public OrganizationService (Organization/membership CRUD) as
// a Connect handler on cfg.HTTPAddr. Unlike cmd/project-admin, it makes no
// unconditional outbound call at all: ADR-0058's self-contained membership
// model means Organization Service never calls IAM Authz's CheckPermission
// or IamPlatformAdminService. It also serves the internal-only
// OrganizationPlatformAdminService (Phase 3 - guarded by
// caller.RequireTrustedSystemService's claim check, not a second gRPC
// dial) on cfg.PlatformHTTPAddr for Project Service's CreateProject/
// ListProjects (Phase 5).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/organizationrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/tokenverify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/organization/v1/organizationv1connect"
	"github.com/lon9/minerva/services/organization"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain and the audit/notification flushes.
const observabilityFlushTimeout = 5 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	// SIGTERM (a rolling deploy, a node drain) and Ctrl-C end run gracefully:
	// in-flight requests drain, then the deferred cleanups run - the queued
	// audit/notification events are flushed and the telemetry exporters are
	// shut down.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Restore the default signal handling once the first signal arrives, so a
	// second Ctrl-C during a slow drain kills the process instead of being
	// swallowed.
	go func() {
		<-ctx.Done()
		stop()
	}()
	var err error
	if len(os.Args) > 1 && os.Args[1] == migrateCommand {
		err = runMigrate(ctx)
	} else {
		err = run(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("organization-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	// platformAuthVerifier authenticates OrganizationPlatformAdminService's
	// callers directly (ADR-0049 Decision 3): PlatformHTTPAddr sits off the
	// public Traefik entrypoint, so - unlike the public OrganizationService
	// below, which relies on ForwardAuth - nothing turns the caller's bearer
	// token into X-Minerva-Principal-* headers on this path. Built before
	// observability.Init, mirroring cmd/mcp-adapter/main.go: fail fast if
	// Hydra's JWKS endpoint is unreachable rather than accept the first real
	// caller's token unverified.
	platformAuthVerifier, err := tokenverify.NewJWKSVerifier(ctx, cfg.JWKSURL, cfg.JWTIssuer, cfg.JWTAudience)
	if err != nil {
		return fmt.Errorf("organization-admin: build token verifier: %w", err)
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "organization-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// `organization-admin migrate` applies the schema (ADR-0143); the serving process never
	// does, so its database user needs no DDL privilege.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "organization-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	organizationRepo := organizationrepo.NewOrganizationRepository(pool)
	memberRepo := organizationrepo.NewMemberRepository(pool)

	// Built after observability.Init (its metrics bind to that MeterProvider)
	// and deferred so the queue is flushed before observability shuts down.
	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "organization-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "ORGANIZATION_ADMIN_AUDIT_WRITER_ADDR", "no Organization events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "organization-admin", shutdownAudit)

	// Same shape as the audit recorder above.
	notificationRecorder, shutdownNotifications, err := newNotificationRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	platformevents.AnnouncePublishing(ctx, logger, "organization-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService, "ORGANIZATION_ADMIN_NOTIFICATION_WORKER_ADDR", "no Organization events are published")
	defer platformevents.ShutdownOnExit(ctx, logger, "organization-admin", shutdownNotifications)

	orgService := organization.NewService(organizationRepo, memberRepo)
	var memberOptions []organization.MemberOption
	if cfg.IAMPlatformAddr != "" {
		iamPlatform, err := svcauth.DialClient(ctx, cfg.IAMPlatformAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			iamv1.NewIamPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial iam platform admin %s: %w", cfg.IAMPlatformAddr, err)
		}
		iamAccess := organization.NewIAMAccessRemover(iamPlatform)
		memberOptions = append(memberOptions, organization.WithAccessRemover(iamAccess), organization.WithUserChecker(iamAccess))
	} else {
		logger.WarnContext(ctx, "organization-admin: ORGANIZATION_ADMIN_IAM_PLATFORM_ADDR is not set; an excluded member keeps their RoleBindings in the Organization's Projects, and no owner can be added")
	}
	memberService := organization.NewMemberService(memberRepo, memberOptions...)
	server := organization.NewServer(orgService, memberService, cfg.InternalProjectID,
		organization.WithAuditRecorder(auditRecorder),
		organization.WithNotificationRecorder(notificationRecorder),
		organization.WithLogger(logger))

	serviceInterceptorOpt, err := observability.NewConnectOtelInterceptor("organization-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptorOpt)
	organizationv1connect.RegisterOrganizationServiceHandler(serviceServer, server)
	mux := newHTTPMux(serviceServer)

	// httpserve.NewServer serves unencrypted HTTP/2 too, so the Connect handler
	// above is also reachable by a real gRPC client, and its Shutdown still
	// drains those connections.
	httpServer := httpserve.NewServer(mux)

	// "tcp4" for the same WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	// OrganizationPlatformAdminService (Phase 3) gets its own listener, never
	// the one behind the public Traefik entrypoint HTTPAddr is exposed
	// through - same shape as cmd/notification-admin's PlatformHTTPAddr.
	// WithTrustRemote links traces to the caller's, as the other
	// internal-only listeners (cmd/iam-admin, cmd/audit-admin,
	// cmd/notification-admin) do.
	platformInterceptorOpt, err := observability.NewConnectOtelInterceptor("organization-admin", otelconnect.WithTrustRemote())
	if err != nil {
		return err
	}
	// platformAuthInterceptorOpt (platform_auth.go, ADR-0049 Decision 3):
	// verifies each caller's bearer token itself, since this listener has no
	// ForwardAuth in front of it to have already done so.
	platformAuthInterceptorOpt := organization.NewPlatformAuthInterceptor(platformAuthVerifier)
	platformServer := organization.NewPlatformServer(memberRepo)
	platformRPC := connect.NewServer(platformInterceptorOpt, platformAuthInterceptorOpt, organization.PlatformBindingInterceptor())
	organizationv1connect.RegisterOrganizationPlatformAdminServiceHandler(platformRPC, platformServer)
	platformMux := newPlatformHTTPMux(platformRPC)
	platformHTTPServer := httpserve.NewServer(platformMux)
	platformListener, err := net.Listen("tcp4", cfg.PlatformHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.PlatformHTTPAddr, err)
	}
	logger.InfoContext(ctx, "organization-admin: OrganizationPlatformAdminService HTTP listening (must stay off the public Traefik entrypoint)", "addr", cfg.PlatformHTTPAddr)
	logger.InfoContext(ctx, "organization-admin: HTTP listening", "addr", cfg.HTTPAddr)

	// Runs until ctx is cancelled (SIGTERM) or either listener fails, then
	// drains both; the deferred audit/notification flush and observability
	// shutdown run only after that returns.
	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: platformHTTPServer, Listener: platformListener},
	)
}

// newHTTPMux builds the mux httpServer serves: servicePath's Connect handler
// (already instrumented via otelconnect) plus a /metrics scrape endpoint.
// Split out so tests can assert routing without organization-admin's full
// dependency wiring.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newPlatformHTTPMux builds the internal-only listener's mux:
// OrganizationPlatformAdminService's Connect handler and nothing else - no
// /metrics, no public OrganizationService. Guarded by the
// trusted_system_service claim alone (services/organization/platform_server.go)
// and must stay off the public listener newHTTPMux serves.
func newPlatformHTTPMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
