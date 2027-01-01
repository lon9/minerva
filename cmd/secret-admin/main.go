// Command secret-admin is Secret Service's process entrypoint
// (docs/design/secret-service-design.md). It serves SecretService behind
// Traefik and ServiceOperatorService on a second internal-only listener, and
// purges deleted secrets. `secret-admin migrate` applies the schema and
// `secret-admin rotate-secret-key` re-encrypts the stored values under the
// active master key. It needs no Kubernetes API access.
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
	"connectrpc.com/connect/v2/connecthttp"

	"connectrpc.com/otelconnect"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/db/secretrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/proto/paas/secret/v1/secretv1connect"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/secret"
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
	switch {
	case len(os.Args) > 1 && os.Args[1] == rotateSecretKeyCommand:
		err = runRotateSecretKey(ctx, os.Stdout)
	case len(os.Args) > 1 && os.Args[1] == migrateCommand:
		err = runMigrate(ctx)
	default:
		err = run(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("secret-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	// Loaded before anything is started: without a usable key the service cannot
	// do its job, so it must not come up.
	keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), cfg.SecretEncryptionKeys)
	if err != nil {
		return fmt.Errorf("load secret encryption keys: %w", err)
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "secret-admin",
		ServiceVersion: observability.BuildInfoVersion(),
		// Message sizes would give away the length of the values (ADR-0153).
		DropRPCMessageSizes: true,
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "secret-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	repo := secretrepo.New(pool)

	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect audit: %w", err)
	}
	auditlog.AnnounceRecording(ctx, logger, "secret-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "SECRET_ADMIN_AUDIT_WRITER_ADDR", "no secret reads or changes are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "secret-admin", shutdownAudit)

	service := secret.NewService(repo, keys, cfg.Limits)
	taskChecker, err := taskowner.Dial(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, "minerva-gateway")
	if err != nil {
		return err
	}
	tenantServer := secret.NewServer(service, authzClient,
		secret.WithAuditRecorder(auditRecorder), secret.WithLogger(logger),
		secret.WithAccessLimiter(secret.NewLimiter(cfg.AccessRate, cfg.AccessBurst, time.Now)), secret.WithTaskChecker(taskChecker))

	if err := secret.RegisterKeyUsageGauge(otel.Meter("github.com/lon9/minerva/services/secret"), repo, logger); err != nil {
		return err
	}

	// The internal listener trusts ForwardAuth's status headers, so a pod that
	// reaches it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "SECRET_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	serviceInterceptor, err := observability.NewConnectOtelInterceptor("secret-admin")
	if err != nil {
		return err
	}
	tenantRPC := connect.NewServer(serviceInterceptor)
	secretv1connect.RegisterSecretServiceHandler(tenantRPC, tenantServer)
	httpServer := httpserve.NewServer(newHTTPMux(tenantRPC, secret.HandlerOptions(cfg.Limits)...))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason documented
	// in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	internalInterceptor, err := observability.NewConnectOtelInterceptor("secret-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	operatorServer := connect.NewServer(internalInterceptor, caller.ReverifyInterceptor(statusVerifier), svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, secret.NewServiceOperatorServer(service))
	platformInterceptor, err := observability.NewConnectOtelInterceptor("secret-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// SecretPlatformService (ADR-0156): config-admin reads a value for the user
	// whose token it forwards. statusVerifier verifies that token too.
	platformServer := connect.NewServer(platformInterceptor, caller.ReverifyInterceptor(statusVerifier), secret.PlatformBindingInterceptor())
	secretv1connect.RegisterSecretPlatformServiceHandler(platformServer, secret.NewPlatformServer(tenantServer, statusVerifier))
	internalMux := observability.NewConnectInternalMux(operatorServer)
	// The platform service reads values, so it refuses an oversized request as
	// the tenant listener does.
	connecthttp.Mount(internalMux, platformServer, secret.HandlerOptions(cfg.Limits)...)
	internalHTTPServer := httpserve.NewServer(internalMux)
	internalListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "secret-admin: ServiceOperatorService + SecretPlatformService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "secret-admin: HTTP listening", "addr", cfg.HTTPAddr)

	// The purge stops with ctx; wait for it before the pool is closed.
	maintenanceCtx, stopMaintenance := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		secret.NewMaintainer(repo, cfg.Limits.DeleteGrace, logger, time.Now).Run(maintenanceCtx, cfg.PurgeInterval)
	}()
	defer func() {
		stopMaintenance()
		<-done
	}()

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: internalHTTPServer, Listener: internalListener},
	)
}

// newHTTPMux serves SecretService plus a /metrics scrape endpoint. It never
// routes ServiceOperatorService.
func newHTTPMux(server *connect.Server, opts ...connecthttp.Option) *http.ServeMux {
	return observability.NewConnectServiceMux(server, opts...)
}
