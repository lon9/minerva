// Command notification-worker is Notification Service's ingest process
// (notification-service-design.md 2章, ADR-0053): it serves
// NotificationIngestService over gRPC, writes accepted events into
// Postgres, and (design doc 4章, Notification Service Phase 4) resolves and
// persists their recipients - PROJECT scope via IamPlatformAdminService's
// ListRoleBindings/ListGroupMembers plus IAM Authz's CheckPermission,
// OPERATOR scope via IamPlatformAdminService's ListOperators. It is split
// from notification-admin (the query API) so ingest load scales
// independently.
//
// Every inbound call is authenticated first: the sender must present a
// token for the ingest-only audience that names a trusted system service
// (ADR-0050, reused). notification-worker's own outbound calls (fan-out)
// authenticate the same way project-admin's do: Hydra Client Credentials
// Grant for the "minerva-gateway" audience, as notification-worker's own
// trusted ServiceAccount (ADR-0025) - fan-out is off entirely
// (config.IAMPlatformAdminAddr empty) until that ServiceAccount is
// registered and configured.
package main

import (
	"context"
	"errors"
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

	"github.com/lon9/minerva/db/notificationrepo"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/grpcserve"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/safehttp"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/tokenverify"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1connect "github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/notification"
)

const (
	// metricsReadHeaderTimeout guards the metrics listener against slow-header
	// clients.
	metricsReadHeaderTimeout = 5 * time.Second

	// observabilityFlushTimeout bounds the final trace/metric flush, which runs
	// after the drain, so the whole shutdown stays within
	// ShutdownTimeout + observabilityFlushTimeout.
	observabilityFlushTimeout = 5 * time.Second
)

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("notification-worker: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	// A failed first fetch of the signing keys does not stop the worker
	// (pkg/tokenverify tolerates a Hydra outage at startup): a mistyped
	// NOTIFICATION_WORKER_JWKS_URL also starts a worker, which then refuses
	// every call Unauthenticated (fail closed, ADR-0050) rather than crash-
	// looping. Once Hydra is reachable the keys are picked up on the next
	// refresh.
	//
	// The refresh goroutine outlives the drain (WithoutCancel, so a key
	// rotated while draining still verifies) and stops when run returns.
	keysCtx, stopKeys := context.WithCancel(context.WithoutCancel(ctx))
	defer stopKeys()
	verifier, err := tokenverify.NewJWKSVerifier(keysCtx, cfg.JWKSURL, cfg.JWTIssuer, cfg.JWTAudience)
	if err != nil {
		return fmt.Errorf("notification-worker: load ingest token verification keys: %w", err)
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "notification-worker",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// notification-admin owns the schema; the worker only connects to it
	// (matching cmd/audit-writer, which never migrates either).
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "notification-worker")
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
	logger.InfoContext(ctx, "notification-worker: postgres ready")

	// One set of instruments for the ingest handler and the auth interceptor.
	// Created after observability.Init, whose MeterProvider they bind to.
	metrics := notification.NewOTelMetrics(otel.Meter(notification.OTelMeterName))
	// events also satisfies notification.Notifier (design doc 6章): every
	// real-time wake, direct or fanned-out, goes through the same
	// EventRepository.Notify/pg_notify regardless of scope.
	events := notificationrepo.NewEventRepository(pool)

	// fanOut resolves and persists PROJECT/OPERATOR scope recipients
	// (design doc 4章). Left nil (IngestServer's nopFanOut default) when
	// cfg.IAMPlatformAdminAddr is unset - loadConfig already guarantees the
	// Hydra credentials it needs are present whenever it is set.
	//
	// iamPlatformAdminClient also backs serviceOperatorServer's
	// OnProjectServiceEnabled below (GrantRoleToServiceGroup), so it is
	// declared at this outer scope rather than only inside the if below.
	var fanOut notification.RecipientFanOut
	var iamPlatformAdminClient iamv1.IamPlatformAdminServiceClient
	if cfg.IAMPlatformAdminAddr != "" {
		var err error
		iamPlatformAdminClient, err = dialIAMPlatformAdmin(cfg)
		if err != nil {
			return fmt.Errorf("dial iam platform admin: %w", err)
		}
		// iamAdminClient is the tenant-facing IamAdminService (Traefik's
		// public "web" entryPoint): ListRoleBindings/ListGroupMembers now
		// live only there, gated by requirePermission like any other caller
		// - satisfied because Project Service's CreateProject already
		// granted notification-worker's own trusted ServiceAccount the
		// "iam.security.reviewer" RoleBinding on every project
		// (GrantRoleToServiceGroup, called from
		// serviceOperatorServer.OnProjectServiceEnabled below). ListOperators
		// (OPERATOR scope) stays on iamPlatformAdminClient.
		iamAdminClient, err := dialIAMAdmin(cfg)
		if err != nil {
			return fmt.Errorf("dial iam admin: %w", err)
		}
		authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
		if err != nil {
			return fmt.Errorf("dial iam authz: %w", err)
		}
		defer func() {
			if err := authzClient.Close(); err != nil {
				logger.ErrorContext(ctx, "notification-worker: closing authz client", "error", err)
			}
		}()
		resolver := notification.NewRecipientResolver(iamAdminClient, iamAdminClient, iamPlatformAdminClient, authzClient, metrics)
		fanOut = notification.NewFanOutService(resolver, notificationrepo.NewRecipientRepository(pool), events, logger)
		logger.InfoContext(ctx, "notification-worker: fan-out is on", "iam_platform_admin_addr", cfg.IAMPlatformAdminAddr, "iam_admin_addr", cfg.IAMAdminAddr)
	} else {
		logger.InfoContext(ctx, "notification-worker: fan-out is off (NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR is unset); events are stored but no notification_recipients are written")
	}

	// Delivery to external destinations (Slack / Discord, ADR-0135) needs the key that opens
	// their sealed webhook URLs. Without it events are stored and fanned out to the bell only.
	// DeliveryFanOut also makes fan-out non-nil when IAM is not configured, so the pending
	// events still get their destination deliveries queued.
	var deliveryWorker *notification.DeliveryWorker
	if cfg.SecretEncryptionKeys != "" {
		keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), cfg.SecretEncryptionKeys)
		if err != nil {
			return fmt.Errorf("load destination secret keys: %w", err)
		}
		deliveries := notificationrepo.NewDeliveryRepository(pool)
		fanOut = notification.NewDeliveryFanOut(fanOut, deliveries)
		deliveryWorker = notification.NewDeliveryWorker(deliveries, keys,
			notification.NewHTTPWebhookSender(safehttp.New(safehttp.Options{SameHostRedirectsOnly: true})),
			notification.NewDestinationDisabledEvents(events, logger), notification.DeliveryWorkerConfig{}, logger)
		logger.InfoContext(ctx, "notification-worker: delivery to notification destinations is on")
	} else {
		logger.InfoContext(ctx, "notification-worker: delivery to notification destinations is off (NOTIFICATION_WORKER_SECRET_ENCRYPTION_KEY_REF is unset)")
	}

	// PublishEvents only stores PROJECT/OPERATOR scope events and marks them
	// pending; fanOutWorker (started below) resolves their recipients, so a
	// large Project's fan-out no longer holds the sender's call open.
	ingest := notification.NewIngestServer(notification.IngestDeps{
		Store:        events,
		FanOutQueued: fanOut != nil,
		Notify:       events,
		Metrics:      metrics,
		Logger:       logger,
	})
	auth := notification.NewIngestAuthInterceptor(verifier, metrics, logger)

	// "tcp4" for the same WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	grpcListener, err := net.Listen("tcp4", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.GRPCAddr, err)
	}
	metricsListener, err := net.Listen("tcp4", cfg.MetricsAddr)
	if err != nil {
		_ = grpcListener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.MetricsAddr, err)
	}
	metricsServer := &http.Server{
		Handler:           newMetricsMux(cfg.PprofEnabled),
		ReadHeaderTimeout: metricsReadHeaderTimeout,
	}
	go func() {
		if err := metricsServer.Serve(metricsListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.ErrorContext(ctx, "notification-worker: metrics server error", "error", err)
		}
	}()
	defer func() { _ = metricsServer.Close() }()

	// ServiceOperatorService (ADR-0029/ADR-0030) is served on its own
	// listener, never behind the ingest gRPC port or the public Traefik
	// entrypoint the tenant IamAdminService/notification-admin sit behind -
	// same "second internal-only listener" shape as cmd/project-admin's
	// ServiceOperatorHTTPAddr. Always listened on, unlike fan-out's own
	// opt-in IAMPlatformAdminAddr: notification.NewServiceOperatorServer
	// fails OnProjectServiceEnabled explicitly when iamPlatformAdminClient is
	// nil (fan-out not configured) rather than the listener not existing.
	serviceOperatorInterceptorOpt, err := observability.NewConnectOtelInterceptor("notification-worker", otelconnect.WithTrustRemote())
	if err != nil {
		return err
	}
	// The handler trusts ForwardAuth's status headers, so a pod that reaches this listener
	// directly must not be able to forge them (ADR-0141, IMP-69). The audience is the
	// gateway's, not the ingest audience cfg.JWTAudience names, so it has its own variables.
	statusVerifier, err := statusauth.FromEnv(ctx, "NOTIFICATION_WORKER_SERVICE_OPERATOR", os.Getenv)
	if err != nil {
		return err
	}
	serviceOperatorServer := notification.NewServiceOperatorServer(iamPlatformAdminClient, events)
	serviceOperatorRPC := connect.NewServer(serviceOperatorInterceptorOpt, caller.ReverifyInterceptor(statusVerifier), svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(serviceOperatorRPC, serviceOperatorServer)
	serviceOperatorMux := observability.NewConnectInternalMux(serviceOperatorRPC)
	serviceOperatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	serviceOperatorHTTPServer := httpserve.NewServer(serviceOperatorMux)

	logger.InfoContext(ctx, "notification-worker: ingest gRPC listening", "addr", cfg.GRPCAddr, "metrics_addr", cfg.MetricsAddr, "service_operator_addr", cfg.ServiceOperatorHTTPAddr)

	// serve (the raw ingest grpc.Server) and httpserve.Serve (the Connect-based
	// ServiceOperatorService) are run side by side rather than through
	// httpserve.All: the ingest server is a *grpc.Server, not an
	// httpserve.Endpoint's *http.Server. Either ending takes the other down
	// with it (runCtx is cancelled), so the process never lingers with only
	// one of its two surfaces alive.
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	running := 2
	errs := make(chan error, 5)
	go func() {
		err := grpcserve.Serve(runCtx, newGRPCServer(cfg, ingest, auth), grpcListener, cfg.ShutdownTimeout)
		cancelRun()
		errs <- err
	}()
	go func() {
		err := httpserve.Serve(runCtx, serviceOperatorHTTPServer, serviceOperatorListener, cfg.ShutdownTimeout)
		cancelRun()
		errs <- err
	}()
	if fanOut != nil {
		// Drains the events PublishEvents marked pending. Two replicas split the
		// queue (ClaimFanOut is SKIP LOCKED) and an unfinished event is retried
		// once its lease runs out, so a crash loses nothing.
		running++
		fanOutWorker := notification.NewFanOutWorker(events, fanOut, notification.FanOutWorkerConfig{Metrics: metrics}, logger)
		go func() {
			err := fanOutWorker.Run(runCtx)
			cancelRun()
			errs <- err
		}()
	}
	if deliveryWorker != nil {
		running++
		go func() {
			err := deliveryWorker.Run(runCtx)
			cancelRun()
			errs <- err
		}()
	}
	running++
	pruner := notification.NewEventPruner(events, cfg.Retention, logger)
	go func() {
		err := pruner.Run(runCtx)
		cancelRun()
		errs <- err
	}()
	var failures []error
	for range running {
		if err := <-errs; err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// dialIAMPlatformAdmin builds a gRPC client to IamPlatformAdminService,
// authenticated as notification-worker's own trusted ServiceAccount via
// Hydra's Client Credentials Grant (pkg/svcauth, ADR-0025 - that
// ServiceAccount must be registered in trusted_system_services via
// IamPlatformAdminService.RegisterTrustedSystemService for
// requireTrustedSystemService to accept ListRoleBindings/ListGroupMembers/
// ListOperators calls) - every call automatically carries a fresh bearer
// token (the underlying oauth2 token source refreshes it as needed).
func dialIAMPlatformAdmin(cfg config) (iamv1.IamPlatformAdminServiceClient, error) {
	return svcauth.DialClient(context.Background(), cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		iamv1.NewIamPlatformAdminServiceClient)
}

// dialIAMAdmin builds a gRPC client to the tenant-facing IamAdminService
// (Traefik's public "web" entryPoint, the same route any ordinary caller
// reaches) - authenticated the same way dialIAMPlatformAdmin is, as
// notification-worker's own trusted ServiceAccount. ListRoleBindings/
// ListGroupMembers calls made through this client succeed only for a
// project where that ServiceAccount already holds the "iam.security.reviewer"
// RoleBinding (granted at project creation, GrantRoleToServiceGroup) -
// requirePermission is not bypassed here.
func dialIAMAdmin(cfg config) (iamv1.IamAdminServiceClient, error) {
	return svcauth.DialClient(context.Background(), cfg.IAMAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		iamv1.NewIamAdminServiceClient)
}
