// Command notification-admin is Notification Service's query process
// (notification-service-design.md 2章): it serves the tenant/CLI-facing
// NotificationService (list/mark-as-read) as a Connect handler, backed
// by Postgres. It is split from notification-worker (ingest) so query load and
// ingest load scale independently.
//
// Phase 5 wires the real services/notification.QueryServer (ListNotifications,
// GetUnreadCount, MarkAsRead, MarkAllAsRead, WatchNotifications) on top of
// db/notificationrepo, plus a notification.Listener relaying Postgres
// LISTEN/NOTIFY into a notification.Broker for real-time delivery (design
// doc 6章). It also serves the Operator-only NotificationPlatformAdminService
// (design doc 7章) on a second listener that must stay off the public
// Traefik entrypoint, mirroring cmd/audit-admin's PlatformHTTPAddr.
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
	"go.opentelemetry.io/otel"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/safehttp"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/proto/paas/notification/v1/notificationv1connect"
	"github.com/lon9/minerva/services/notification"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// after the drain, so the whole shutdown stays within
// ShutdownTimeout + observabilityFlushTimeout.
const observabilityFlushTimeout = 5 * time.Second

// senderShutdownTimeout bounds flushing any notification-worker publish still
// in flight on the way out, mirroring cmd/project-admin's
// notificationShutdownTimeout.
const senderShutdownTimeout = 10 * time.Second

// poolReservedConnsForListener accounts for the one pool.Acquire'd
// connection notification.Listener holds for the lifetime of the process to
// run its LISTEN session (design doc 6章). Without this reservation,
// cfg.DatabaseMaxConns would silently overstate query capacity by one
// connection per replica. With it, DatabaseMaxConns keeps meaning "query
// capacity" and the per-replica Postgres connection budget is exactly
// DatabaseMaxConns + poolReservedConnsForListener, so operators can size
// Postgres's max_connections directly from
// replicas * (DatabaseMaxConns + poolReservedConnsForListener) as
// notification-admin scales out (docs/todo/notification-service-implementation-todo.md
// Phase 5's LISTEN-scaling item).
const poolReservedConnsForListener = 1

// listenerPoolMaxConns returns maxConns plus poolReservedConnsForListener,
// so the pool budget passed to dbconfig.NewPoolConfig keeps meaning "query
// capacity + the Listener's held LISTEN session" (see
// poolReservedConnsForListener above).
func listenerPoolMaxConns(maxConns int32) int32 {
	return maxConns + poolReservedConnsForListener
}

// queryPoolMaxConns is the main pool's size: when the Listener has its own
// connection (ListenDatabaseURL) the pool is pure query capacity, otherwise one
// connection is reserved for the shared Listener.
func queryPoolMaxConns(cfg config) int32 {
	if cfg.ListenDatabaseURL != "" {
		return cfg.DatabaseMaxConns
	}
	return listenerPoolMaxConns(cfg.DatabaseMaxConns)
}

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var err error
	if len(os.Args) > 1 && os.Args[1] == migrateCommand {
		err = runMigrate(ctx)
	} else {
		err = run(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("notification-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "notification-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// notification-admin owns the schema, but `notification-admin migrate`
	// applies it; the serving process never does, so its database user needs no
	// DDL privilege.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, queryPoolMaxConns(cfg), "notification-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	// The LISTEN session uses its own single-connection pool against the primary
	// when a dedicated URL is configured; otherwise it shares the query pool.
	listenPool := pool
	if cfg.ListenDatabaseURL != "" {
		listenCfg, err := dbconfig.NewPoolConfig(cfg.ListenDatabaseURL, poolReservedConnsForListener, "notification-admin-listen")
		if err != nil {
			return err
		}
		listenPool, err = pgxpool.NewWithConfig(ctx, listenCfg)
		if err != nil {
			return fmt.Errorf("connect postgres (listen): %w", err)
		}
		defer listenPool.Close()
	}

	// Dialed against the local Node Agent's UDS first, falling back to IAM
	// Authz directly if that socket is unreachable (ADR-0012). Unused until
	// Phase 4's PROJECT-scope fan-out; held here so later phases only add a
	// caller, not new wiring.
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()
	logger.InfoContext(ctx, "notification-admin: postgres and iam authz ready")

	// broker fans out real-time delivery to local WatchNotifications
	// streams; the goroutine below is the dedicated Postgres LISTEN session
	// that feeds it (design doc 6章). It is joined via listenerDone before
	// pool.Close() runs (deferred above), so it always releases its held
	// connection cleanly instead of racing shutdown.
	broker := notification.NewBroker()
	listenerDone := make(chan struct{})
	go func() {
		defer close(listenerDone)
		notification.NewListener(listenPool, broker, logger).Run(ctx)
	}()

	queryDeps := notification.QueryDeps{
		Events: notificationrepo.NewEventRepository(pool),
		Reads:  notificationrepo.NewReadRepository(pool),
		Broker: broker,
		Logger: logger,
	}

	// Destinations (ADR-0135) need a key ring to seal webhook URLs. Without
	// NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF the RPCs answer Unimplemented
	// and notifications are served as before.
	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect audit-writer: %w", err)
	}
	auditlog.AnnounceRecording(ctx, logger, "notification-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "NOTIFICATION_ADMIN_AUDIT_WRITER_ADDR", "no events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "notification-admin", shutdownAudit)
	if cfg.SecretEncryptionKeys != "" {
		keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), cfg.SecretEncryptionKeys)
		if err != nil {
			return fmt.Errorf("load destination encryption keys: %w", err)
		}
		queryDeps.Destinations = &notification.DestinationDeps{
			Service: notification.NewDestinationService(
				notificationrepo.NewDestinationRepository(pool), keys,
				notification.NewHTTPWebhookSender(safehttp.New(safehttp.Options{SameHostRedirectsOnly: true})), logger),
			Authz: authzClient,
			Audit: auditRecorder,
		}
	} else {
		logger.WarnContext(ctx, "notification-admin: NOTIFICATION_ADMIN_SECRET_ENCRYPTION_KEY_REF is not set; notification destinations are disabled")
	}
	queryServer, err := notification.NewQueryServer(queryDeps)
	if err != nil {
		return fmt.Errorf("build query server: %w", err)
	}
	mux, err := newHTTPMux(queryServer)
	if err != nil {
		return err
	}

	// SendNotification publishes to notification-worker's ingest exactly the
	// same way any other source service does (pkg/platformevents, ADR-0053) -
	// notification-admin is never itself a second writer of
	// notification_events. Must be built after observability.Init (its
	// metrics bind to the process MeterProvider).
	sender, err := platformevents.Dial(cfg.NotificationWorkerAddr,
		platformevents.Config{
			SourceService: cfg.NotificationSourceService,
			Metrics:       platformevents.NewOTelMetrics(otel.Meter(platformevents.OTelMeterName)),
			Logger:        logger,
		},
		grpc.WithPerRPCCredentials(platformevents.NewIngestCredentials(context.WithoutCancel(ctx), cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret)),
	)
	if err != nil {
		return fmt.Errorf("dial notification worker: %w", err)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), senderShutdownTimeout)
		defer cancel()
		if err := sender.Shutdown(shutdownCtx); err != nil {
			logger.ErrorContext(ctx, "notification-admin: shutting down notification-worker sender", "error", err)
		}
	}()

	// The Operator-only platform-scope query API (design doc 7章). No IAM
	// call: the guard is the is_operator claim ForwardAuth forwards
	// (ADR-0049). It shares queryDeps with the tenant QueryServer above
	// (same storage and Broker), just behind a different guard.
	platformServer, err := notification.NewPlatformServer(queryDeps, sender)
	if err != nil {
		return fmt.Errorf("build platform server: %w", err)
	}
	// The internal listener's guards trust ForwardAuth's status headers, so a pod that
	// reaches it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "NOTIFICATION_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	platformMux, err := newPlatformHTTPMux(platformServer, caller.ReverifyInterceptor(statusVerifier))
	if err != nil {
		return err
	}
	// httpserve.NewServer serves HTTP/1.1 and unencrypted HTTP/2, so a real gRPC
	// client can reach the Connect handler.
	httpServer := httpserve.NewServer(mux)
	// "tcp4" for the same WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "notification-admin: HTTP listening", "addr", cfg.HTTPAddr)

	// NotificationPlatformAdminService gets its own listener, never the one
	// behind the public Traefik entrypoint (design doc 7章; same shape as
	// cmd/audit-admin's PlatformHTTPAddr).
	platformHTTPServer := httpserve.NewServer(platformMux)
	platformListener, err := net.Listen("tcp4", cfg.PlatformHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.PlatformHTTPAddr, err)
	}
	logger.InfoContext(ctx, "notification-admin: NotificationPlatformAdminService HTTP listening (must stay off the public Traefik entrypoint)", "addr", cfg.PlatformHTTPAddr)

	serveErr := httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: platformHTTPServer, Listener: platformListener},
	)
	<-listenerDone
	return serveErr
}

// newHTTPMux builds the mux the HTTP server serves: NotificationService's
// Connect handler (instrumented via otelconnect) and the /metrics scrape
// endpoint. NotificationIngestService is deliberately absent: ingest belongs
// to notification-worker.
func newHTTPMux(notificationService notificationv1connect.NotificationServiceHandler) (*http.ServeMux, error) {
	interceptorOpt, err := observability.NewConnectOtelInterceptor("notification-admin")
	if err != nil {
		return nil, err
	}
	server := connect.NewServer(interceptorOpt)
	notificationv1connect.RegisterNotificationServiceHandler(server, notificationService)
	return observability.NewConnectServiceMux(server), nil
}

// newPlatformHTTPMux builds the mux of the internal-only listener: the
// NotificationPlatformAdminService Connect handler and nothing else. It is
// guarded by the is_operator claim alone and must stay off the public
// listener. The tenant API, ingest and /metrics are deliberately absent.
// WithTrustRemote links traces to the caller's, as the other internal-only
// listeners (cmd/iam-admin, cmd/audit-admin) do.
func newPlatformHTTPMux(platformService notificationv1connect.NotificationPlatformAdminServiceHandler, reverify connect.ServerInterceptor) (*http.ServeMux, error) {
	interceptorOpt, err := observability.NewConnectOtelInterceptor("notification-admin", otelconnect.WithTrustRemote())
	if err != nil {
		return nil, err
	}
	server := connect.NewServer(interceptorOpt, reverify, notification.BindingInterceptor())
	notificationv1connect.RegisterNotificationPlatformAdminServiceHandler(server, platformService)
	return observability.NewConnectInternalMux(server), nil
}
