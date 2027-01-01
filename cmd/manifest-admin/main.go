// Command manifest-admin is the manifest service's process entrypoint
// (ADR-0179). It serves ManifestService behind Traefik and
// ServiceOperatorService on a second internal-only listener. Its database
// holds registered templates only: resources are read and written through the
// public gateway with the caller's own token, which therefore stays in this
// process. `manifest-admin migrate` applies the schema.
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

	"github.com/jackc/pgx/v5/pgxpool"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"connectrpc.com/otelconnect"

	"github.com/lon9/minerva/db/manifestrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/proto/paas/manifest/v1/manifestv1connect"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/manifest"
)

// observabilityFlushTimeout bounds the final trace/metric flush.
const observabilityFlushTimeout = 5 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Restore default signal handling after the first signal so a second Ctrl-C
	// during a slow drain kills the process.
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
		logger.Error("manifest-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "manifest-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "manifest-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	templates := manifestrepo.New(pool)

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect audit: %w", err)
	}
	auditlog.AnnounceRecording(ctx, logger, "manifest-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "MANIFEST_ADMIN_AUDIT_WRITER_ADDR", "changes to templates are not recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "manifest-admin", shutdownAudit)

	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	organizations, closeOrganizations, err := newOrganizations(ctx, cfg)
	if err != nil {
		return err
	}
	defer closeOrganizations()
	if organizations == nil {
		logger.InfoContext(ctx, "manifest-admin: templates are not published to Organizations (MANIFEST_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR is unset)")
	}

	// The internal listener trusts ForwardAuth's status headers, so a pod that
	// reaches it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "MANIFEST_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	serviceInterceptor, err := observability.NewConnectOtelInterceptor("manifest-admin")
	if err != nil {
		return err
	}
	tenantRPC := connect.NewServer(serviceInterceptor)
	manifestv1connect.RegisterManifestServiceHandler(tenantRPC, manifest.NewServer(authzClient,
		gatewayBackends{host: cfg.GatewayURL, limits: cfg.Limits},
		manifest.WithLimits(cfg.Limits), manifest.WithLogger(logger),
		manifest.WithTemplates(templates), manifest.WithOrganizations(organizations), manifest.WithAuditRecorder(auditRecorder)))
	httpServer := httpserve.NewServer(newHTTPMux(tenantRPC, manifest.HandlerOptions(cfg.Limits)...))

	internalInterceptor, err := observability.NewConnectOtelInterceptor("manifest-admin", otelconnect.WithTrustRemote())
	if err != nil {
		return err
	}
	operatorServer := connect.NewServer(internalInterceptor, caller.ReverifyInterceptor(statusVerifier), svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, manifest.NewServiceOperatorServer(templates))
	platformAdminServer := connect.NewServer(internalInterceptor, caller.ReverifyInterceptor(statusVerifier), manifest.BindingInterceptor())
	manifestv1connect.RegisterManifestPlatformAdminServiceHandler(platformAdminServer,
		manifest.NewPlatformAdminServer(templates, cfg.Limits, manifest.WithPlatformAuditRecorder(auditRecorder)))
	internalHTTPServer := httpserve.NewServer(newServiceOperatorMux(cfg.Limits, operatorServer, platformAdminServer))

	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason documented
	// in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	internalListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "manifest-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "manifest-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: internalHTTPServer, Listener: internalListener},
	)
}

// newServiceOperatorMux serves ServiceOperatorService and the Operator-only
// ManifestPlatformAdminService, and nothing else: it must stay off the public
// listener.
func newServiceOperatorMux(limits manifest.Limits, servers ...*connect.Server) *http.ServeMux {
	mux := http.NewServeMux()
	for _, server := range servers {
		connecthttp.Mount(mux, server, manifest.HandlerOptions(limits)...)
	}
	return mux
}

// newHTTPMux serves ManifestService plus a /metrics scrape endpoint. It never
// routes ServiceOperatorService.
func newHTTPMux(server *connect.Server, opts ...connecthttp.Option) *http.ServeMux {
	return observability.NewConnectServiceMux(server, opts...)
}
