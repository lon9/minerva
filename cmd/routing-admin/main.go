// Command routing-admin is Routing Service's process entrypoint
// (docs/design/routing-service-design.md). It serves RoutingService (custom domain
// claims, Postgres) on the tenant listener, ServiceOperatorService and
// RoutingPlatformAdminService on a second internal-only listener, and runs the
// DNS verification worker that promotes verified claims into CustomDomain CRDs
// in the workload clusters.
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

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/taskowner"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/routing/v1/routingv1connect"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/routing"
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
		logger.Error("routing-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "routing-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// `routing-admin migrate` applies the schema (ADR-0143); the serving process never
	// does, so its database user needs no DDL privilege.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "routing-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	clusters, err := kubeclient.StartRegistryFromEnv(ctx, os.Getenv, logger)
	if err != nil {
		return err
	}
	projectClient, err := svcauth.DialClient(ctx, cfg.ProjectAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		projectv1.NewProjectServiceClient)
	if err != nil {
		return fmt.Errorf("dial project service: %w", err)
	}
	var roleGranter svcoperator.ServiceGroupRoleGranter
	if cfg.IAMPlatformAdminAddr != "" {
		iamPlatformAdmin, err := svcauth.DialClient(ctx, cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			iamv1.NewIamPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial iam platform admin: %w", err)
		}
		roleGranter = iamPlatformAdmin
	}
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect audit-writer: %w", err)
	}
	auditlog.AnnounceRecording(ctx, logger, "routing-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "ROUTING_ADMIN_AUDIT_WRITER_ADDR", "no custom domain events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "routing-admin", shutdownAudit)

	notifier, shutdownNotifications, err := newNotificationRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect notification-worker: %w", err)
	}
	platformevents.AnnouncePublishing(ctx, logger, "routing-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService, "ROUTING_ADMIN_NOTIFICATION_WORKER_ADDR", "no custom domain notifications are published")
	defer platformevents.ShutdownOnExit(ctx, logger, "routing-admin", shutdownNotifications)

	domains := routingrepo.NewCustomDomainRepository(pool)
	blocked := routingrepo.NewBlockedHostnameRepository(pool)
	clusterResolver := routing.NewProjectClusterResolver(projectClient)
	realizer := &routing.KubeRealizer{Kube: clusters}
	policy := routing.HostnamePolicy{AppsBaseDomain: cfg.AppsBaseDomain, ReservedDomains: cfg.ReservedDomains}
	checker := &routing.Checker{
		Resolver:   &routing.DNSResolver{Servers: cfg.DNSResolvers},
		ProbeHost:  cfg.ProbeHost(),
		AllowedCAA: cfg.IssuerAllowedCAA,
		Now:        time.Now,
	}
	targets := &routing.KubeTargetDirectory{Clusters: clusterResolver, Kube: clusters}
	service := &routing.Service{
		Store:     domains,
		Targets:   targets,
		Clusters:  clusterResolver,
		Certs:     &routing.KubeCertificateReader{Kube: clusters},
		Blocklist: blocked,
		Policy:    policy,
		Checker:   checker,
		Realizer:  realizer,
		Now:       time.Now,
	}
	platform := &routing.PlatformService{
		Store: domains, Blocks: blocked, Realizer: realizer, Policy: policy, Views: service, Now: time.Now,
	}
	// The instruments bind to the process MeterProvider observability.Init installed.
	meter := otel.Meter(routing.OTelMeterName)
	if err := routing.RegisterDomainStateGauge(meter, domains); err != nil {
		return err
	}
	verifier := &routing.Verifier{
		Store: domains, Checker: checker, Realizer: realizer, Now: time.Now,
		Metrics: routing.NewOTelMetrics(meter), Notifications: notifier, Audit: auditRecorder,
	}
	syncer := &routing.Syncer{
		Store: domains, Reader: &routing.KubeRealizationReader{Kube: clusters}, Realizer: realizer, Targets: targets, Now: time.Now, Notifications: notifier, Audit: auditRecorder,
	}

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("routing-admin")
	if err != nil {
		return err
	}
	taskChecker, err := taskowner.Dial(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, "minerva-gateway")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor)
	routingv1connect.RegisterRoutingServiceHandler(serviceServer, routing.NewServer(service, authzClient, routing.WithAuditRecorder(auditRecorder), routing.WithTaskChecker(taskChecker)))
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	internalInterceptor, err := observability.NewConnectOtelInterceptor("routing-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "ROUTING_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(internalInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, routing.NewServiceOperatorServer(roleGranter, service))
	platformServer := connect.NewServer(internalInterceptor, reverify, routing.BindingInterceptor())
	routingv1connect.RegisterRoutingPlatformAdminServiceHandler(platformServer, routing.NewPlatformServer(platform, routing.WithPlatformAudit(auditRecorder, cfg.InternalProjectID), routing.WithPlatformNotifications(notifier)))
	internalHTTPServer := httpserve.NewServer(newInternalMux(operatorServer, platformServer))
	internalListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "routing-admin: ServiceOperatorService and RoutingPlatformAdminService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "routing-admin: HTTP listening", "addr", cfg.HTTPAddr)

	workerCtx, stopWorker := context.WithCancel(ctx)
	defer stopWorker()
	go func() {
		if err := verifier.Run(workerCtx, cfg.VerifyInterval); err != nil {
			logger.ErrorContext(ctx, "routing-admin: verification worker stopped", "error", err)
		}
	}()

	go func() {
		if err := syncer.Run(workerCtx, cfg.SyncInterval, cfg.SweepInterval); err != nil {
			logger.ErrorContext(ctx, "routing-admin: sync worker stopped", "error", err)
		}
	}()

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: internalHTTPServer, Listener: internalListener},
	)
}

// newHTTPMux serves the tenant RoutingService plus a /metrics scrape endpoint.
// It never routes the internal services.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newInternalMux serves ServiceOperatorService and RoutingPlatformAdminService
// and nothing else: no /metrics and no tenant RoutingService. Both are guarded
// by platform status claims alone (trusted_system_service), so it must stay
// off the public listener.
func newInternalMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
