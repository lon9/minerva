// Command pubsub-admin is PubSub Service's process entrypoint
// (docs/design/pubsub-service-design.md). It serves PubSubService on the tenant
// listener, ServiceOperatorService and PubSubPlatformAdminService on a second
// internal-only listener, and runs the Converger that drives Postgres rows into the Tenant NATS cluster.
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
	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/natsaccount"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/proto/paas/pubsub/v1/pubsubv1connect"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/pubsub"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain.
const observabilityFlushTimeout = 5 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Restore default signal handling after the first signal so a second
	// Ctrl-C during a slow drain kills the process.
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
		logger.Error("pubsub-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "pubsub-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// `pubsub-admin migrate` applies the schema (ADR-0143); the serving process never
	// does, so its database user needs no DDL privilege.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "pubsub-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	restCfg, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("load kubernetes config: %w", err)
	}
	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return fmt.Errorf("build kubernetes client: %w", err)
	}
	signer, err := natsaccount.NewKeySigner(ctx,
		natsaccount.NewSecretKeyStore(clientset.CoreV1().Secrets(cfg.KeyNamespace)), cfg.OperatorKeyRef)
	if err != nil {
		return fmt.Errorf("load nats operator key: %w", err)
	}

	backend := pubsub.NewNATSBackend(pubsub.NATSBackendConfig{
		URL:        cfg.NATSURL,
		Signer:     signer,
		SystemAuth: nats.UserCredentials(cfg.NATSSystemCreds),
		Replicas:   cfg.NATSReplicas,
	})
	defer backend.Close()

	accounts := pubsubrepo.NewAccountRepository(pool)
	topics := pubsubrepo.NewTopicRepository(pool)
	subscriptions := pubsubrepo.NewSubscriptionRepository(pool)
	revocations := pubsubrepo.NewRevocationRepository(pool)

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect audit-writer: %w", err)
	}
	auditlog.AnnounceRecording(ctx, logger, "pubsub-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "PUBSUB_ADMIN_AUDIT_WRITER_ADDR", "no events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "pubsub-admin", shutdownAudit)

	notifier, shutdownNotifications, err := newNotificationRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect notification-worker: %w", err)
	}
	platformevents.AnnouncePublishing(ctx, logger, "pubsub-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService, "PUBSUB_ADMIN_NOTIFICATION_WORKER_ADDR", "no account notifications are published")
	defer platformevents.ShutdownOnExit(ctx, logger, "pubsub-admin", shutdownNotifications)

	service := pubsub.NewService(pubsub.ServiceConfig{
		Topics:        topics,
		Subscriptions: subscriptions,
		Accounts:      accounts,
		Revocations:   revocations,
		Signer:        signer,
		Backend:       backend,
		Usage:         backend,
		Messages:      backend,
		Quota:         pubsub.StaticQuota(cfg.Quota),
		ServerURL:     cfg.PublicNATSURL,
		// The quota counts every replica of a Stream.
		MaxTotalTopicBytes: cfg.AccountMaxDiskBytes / int64(backend.Replicas()),
	})
	converger := pubsub.NewConverger(pubsub.ConvergerConfig{
		Accounts:      accounts,
		Topics:        topics,
		Subscriptions: subscriptions,
		Revocations:   revocations,
		Backend:       backend,
		Signer:        signer,
		Limits:        pubsub.StaticLimits(cfg.AccountLimits),
		Metrics:       pubsub.NewOTelMetrics(otel.Meter(pubsub.OTelMeterName)),
	})

	if err := pubsub.RegisterStateGauge(otel.Meter(pubsub.OTelMeterName), pubsub.StateCountSources{
		Account: accounts, Topic: topics, Subscription: subscriptions,
	}); err != nil {
		return err
	}
	if err := pubsub.RegisterCapacityGauge(otel.Meter(pubsub.OTelMeterName), backend); err != nil {
		return err
	}

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("pubsub-admin")
	if err != nil {
		return err
	}
	taskChecker, err := taskowner.Dial(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience)
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor)
	pubsubv1connect.RegisterPubSubServiceHandler(serviceServer, pubsub.NewServer(service, authzClient,
		pubsub.WithAuditRecorder(auditRecorder), pubsub.WithTaskChecker(taskChecker)))
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	internalInterceptor, err := observability.NewConnectOtelInterceptor("pubsub-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "PUBSUB_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(internalInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, pubsub.NewServiceOperatorServer(service))
	platformServer := connect.NewServer(internalInterceptor, reverify, pubsub.BindingInterceptor())
	pubsubv1connect.RegisterPubSubPlatformAdminServiceHandler(platformServer, pubsub.NewPlatformServer(pubsub.NewPlatformService(accounts), pubsub.WithPlatformAudit(auditRecorder), pubsub.WithPlatformNotifications(notifier)))
	internalHTTPServer := httpserve.NewServer(newInternalMux(operatorServer, platformServer))
	internalListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "pubsub-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "pubsub-admin: HTTP listening", "addr", cfg.HTTPAddr)

	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	go converger.Run(workerCtx)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: internalHTTPServer, Listener: internalListener},
	)
}

// newHTTPMux serves the tenant PubSubService plus a /metrics scrape endpoint.
// It never routes ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newInternalMux serves ServiceOperatorService and nothing else: no /metrics
// and no tenant PubSubService. It is guarded by platform status claims alone,
// so it must stay off the public listener.
func newInternalMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
