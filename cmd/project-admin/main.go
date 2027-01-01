// Command project-admin is Project Service's process entrypoint
// (project-service-design.md 2章): a single low-frequency CRUD process
// (unlike IAM's Admin/Authz split - Project Service never makes an
// authorization decision itself). It serves ProjectService (Project/
// Environment CRUD) as a Connect handler, calling IamPlatformAdminService's
// GrantProjectAdminRole to grant a new Project's creator the admin role
// (ADR-0025/ADR-0031) via a gRPC client authenticated as Project Service's
// own trusted ServiceAccount (Client Credentials Grant, registered in
// trusted_system_services by a human Operator).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"

	"connectrpc.com/otelconnect"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/proto/paas/project/v1/projectv1connect"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/project"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain and the audit flush.
const observabilityFlushTimeout = 5 * time.Second

// deletionCascadeInterval is how often the Project deletion cascade's driver
// loop ticks (ADR-0074). Deletion is slow and background, so a coarse cadence
// is plenty; each tick advances every DELETING Project by one stage.
const deletionCascadeInterval = 30 * time.Second

// taskSweepInterval is how often expired Tasks are closed and closing ones
// cleaned up (ADR-0157); CloseTask takes effect within one interval.
const taskSweepInterval = 15 * time.Second

// clusterActivationInterval is how often a replica judges whether to activate a
// standby cluster (ADR-0146). The thresholds must leave room for more than one
// interval's growth.
const clusterActivationInterval = time.Minute

// provisioningInterval is how often Projects left half-created by a stopped CreateProject
// (REL-016) are finished.
const provisioningInterval = time.Minute

func main() {
	logger := observability.NewLogger(os.Stdout)
	// SIGTERM (a rolling deploy, a node drain) and Ctrl-C end run gracefully:
	// in-flight requests drain, then the deferred cleanups run - the queued
	// audit events are flushed and the telemetry exporters are shut down.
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
		logger.Error("project-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "project-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// `project-admin migrate` applies the schema (ADR-0143); the serving process
	// never does, so its database user needs no DDL privilege.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "project-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	// A list that cannot be read or parsed stops the start here; later changes are
	// read while serving, and a bad one keeps the list in use.
	clusterList, err := project.NewClusterListFile(ctx, cfg.ClustersFile, projectrepo.NewClusterRepository(pool), cfg.DefaultClusterUnused)
	if err != nil {
		return fmt.Errorf("PROJECT_ADMIN_CLUSTERS_FILE: %w", err)
	}
	clusterList.Watch(ctx, clusterListRefreshInterval, logger)

	// After observability.Start: the gauges bind to the MeterProvider it installs.
	if err := project.RegisterClusterCapacityGauges(otel.Meter("minerva.project"),
		projectrepo.NewClusterRepository(pool), cfg.Capacity); err != nil {
		return err
	}

	projectRepo := projectrepo.NewProjectRepository(pool)
	environmentRepo := projectrepo.NewEnvironmentRepository(pool)

	iamPlatformAdminClient, err := dialIAMPlatformAdmin(cfg)
	if err != nil {
		return fmt.Errorf("dial iam platform admin: %w", err)
	}
	owners := project.NewIAMOwnerGranter(iamPlatformAdminClient)

	// organizationPlatformAdminClient (ADR-0058 Decision 6): CreateProject's
	// CheckMembership guard and ListProjects' ListOrganizationIDsForPrincipal
	// filter both call Organization Service's internal-only
	// OrganizationPlatformAdminService, authenticated as the same trusted
	// ServiceAccount/token dialIAMPlatformAdmin above already uses (ADR-0049's
	// claim-based trust is not audience-scoped, so no separate registration
	// step is needed).
	organizationPlatformAdminClient, err := dialOrganizationPlatformAdmin(cfg)
	if err != nil {
		return fmt.Errorf("dial organization platform admin: %w", err)
	}
	organizations := project.NewOrganizationMembershipClient(organizationPlatformAdminClient)

	// authzClient answers requirePermission's CheckPermission calls
	// (docs/todo/project-service-implementation-todo.md's "known gap"): dialed
	// against the local Node Agent's UDS first, falling back to IAM Authz
	// directly if that socket is unreachable (design doc 6.6), the same
	// path cmd/iam-admin/main.go's identical guard uses.
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	serviceEnablementRepo := projectrepo.NewServiceEnablementRepository(pool)
	// serviceOperatorDialer (ADR-0029/0030): EnableService dials whatever
	// operator_endpoint the target service is registered under - mirrors
	// cmd/iam-admin's identically-shaped dialer, so this binary never
	// imports another service's Go package either. operator_endpoint now
	// names deploy/helm/traefik/dynamic's internal-entryPoint ServiceOperatorService
	// router, not the target's raw listener directly, so every call must
	// carry the same Hydra-issued bearer token dialIAMPlatformAdmin already
	// attaches - without it, ForwardAuth (and, downstream, pkg/caller)
	// rejects the call with "missing X-Minerva-Principal-Id header". Wrapped
	// in serviceOperatorDialCache so EnableService and CreateProject (which
	// runs this on every single call via NotificationServiceEnabler below)
	// share one dialed client per endpoint instead of leaking a fresh gRPC
	// connection per call.
	dialCache := newServiceOperatorDialCache(func(endpoint string) (serviceoperatorv1.ServiceOperatorServiceClient, error) {
		return dialServiceOperator(ctx, cfg, endpoint)
	})
	serviceOperatorDialer := project.ServiceOperatorDialer(dialCache.dialCached)
	enablementService := project.NewServiceEnablementService(
		serviceEnablementRepo,
		project.NewIAMTrustedServiceEndpointResolver(iamPlatformAdminClient),
		project.NewGRPCServiceOperatorNotifier(serviceOperatorDialer),
		project.WithServiceRegistry(project.NewIAMServiceRegistry(iamPlatformAdminClient)),
	)

	// notificationEnabler (project.CoreServiceEnabler): unlike
	// enablementService above, Notification Service is not an opt-in
	// ServiceEnablementService.EnableService target - CreateProject calls it
	// directly and unconditionally for every new Project, reusing the exact
	// same endpoint-resolution/dial collaborators.
	notificationEnabler := project.NewNotificationServiceEnabler(
		project.NewIAMTrustedServiceEndpointResolver(iamPlatformAdminClient),
		project.NewGRPCServiceOperatorNotifier(serviceOperatorDialer),
	)

	// Built after observability.Init (its metrics bind to that MeterProvider)
	// and deferred so the queue is flushed before observability shuts down.
	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "project-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "PROJECT_ADMIN_AUDIT_WRITER_ADDR", "no Project events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "project-admin", shutdownAudit)

	// Built after observability.Init (its metrics bind to that MeterProvider)
	// and deferred so the queue is flushed before observability shuts down -
	// same shape as the audit recorder above.
	notificationRecorder, shutdownNotifications, err := newNotificationRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	platformevents.AnnouncePublishing(ctx, logger, "project-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService, "PROJECT_ADMIN_NOTIFICATION_WORKER_ADDR", "no Project events are published")
	defer platformevents.ShutdownOnExit(ctx, logger, "project-admin", shutdownNotifications)

	// deletionCascade (ADR-0074): the forward-only saga that turns an expired
	// DELETE_REQUESTED Project into DELETING and drives each service's
	// OnProjectDeleted stage by stage. Its tick is guarded by a Postgres
	// advisory lock, so running several project-admin replicas is safe.
	deletionCascade := project.NewDeletionCascade(project.DeletionCascadeDeps{
		Projects:    projectRepo,
		Tasks:       projectrepo.NewDeletionTaskRepository(pool),
		Registry:    project.NewIAMServiceRegistry(iamPlatformAdminClient),
		Enablements: serviceEnablementRepo,
		Deleter:     project.NewGRPCServiceOperatorNotifier(serviceOperatorDialer),
		Events:      notificationRecorder,
		Audit:       auditRecorder,
		Locker:      projectrepo.NewDeletionLocker(pool),
	})

	// publishers (ADR-0090, ADR-0100): publish Project lifecycle state and each
	// Project's enabled services to NATS JetStream for IAM and other
	// subscribers. nil when PROJECT_ADMIN_NATS_URL is unset, in which case the
	// relays below are off.
	publishers, closeEventBus, err := connectEventPublishers(ctx, cfg)
	if err != nil {
		return err
	}
	defer closeEventBus()
	if publishers.State == nil {
		logger.InfoContext(ctx, "project-admin: event bus publishing is off (PROJECT_ADMIN_NATS_URL is unset); Project state and enabled services are not published")
	} else {
		logger.InfoContext(ctx, "project-admin: event bus publishing is on", "nats", cfg.NATSURL, "replicas", cfg.NATSReplicas)
	}

	projectService := project.NewService(projectRepo, owners, notificationEnabler, organizations)
	environmentService := project.NewEnvironmentService(environmentRepo,
		project.WithEnvironmentDeletionHook(project.NewEnvironmentDeletionHook(
			serviceEnablementRepo,
			project.NewIAMTrustedServiceEndpointResolver(iamPlatformAdminClient),
			project.NewGRPCServiceOperatorNotifier(serviceOperatorDialer),
		)))
	serverOpts := []project.ServerOption{
		project.WithAuditRecorder(auditRecorder),
		project.WithNotificationRecorder(notificationRecorder),
		project.WithLogger(logger),
	}
	if cfg.ApplicationPlatformAddr == "" {
		logger.InfoContext(ctx, "project-admin: Environment status is off (PROJECT_ADMIN_APPLICATION_PLATFORM_ADDR is unset)")
	} else {
		applicationPlatform, err := dialApplicationPlatform(cfg)
		if err != nil {
			return fmt.Errorf("dial application platform: %w", err)
		}
		serverOpts = append(serverOpts,
			project.WithEnvironmentStatus(project.NewApplicationEnvironmentStatusReader(applicationPlatform)),
			project.WithEnvironmentSuspend(project.NewApplicationEnvironmentSuspender(applicationPlatform)))
	}
	taskRepo := projectrepo.NewTaskRepository(pool)
	serverOpts = append(serverOpts, project.WithTasks(project.NewTaskService(taskRepo)))
	server := project.NewServer(projectService, environmentService, enablementService, authzClient, serverOpts...)

	serviceInterceptorOpt, err := observability.NewConnectOtelInterceptor("project-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptorOpt)
	projectv1connect.RegisterProjectServiceHandler(serviceServer, server)
	mux := newHTTPMux(serviceServer)

	// httpserve.NewServer serves unencrypted HTTP/2 too, so the Connect handler
	// above is also reachable by a real gRPC client (plain HTTP/1.1 cannot
	// carry gRPC's framing), and its Shutdown still drains those connections.
	httpServer := httpserve.NewServer(mux)

	// "tcp4" for the same WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	// ServiceOperatorService (ADR-0029) and ProjectPlatformAdminService
	// (ADR-0057) share one listener, never behind the public Traefik
	// entrypoint HTTPAddr is exposed through - same "second internal-only
	// listener" shape as cmd/iam-admin's PlatformHTTPAddr/
	// IamPlatformAdminService, and the same "join the existing internal
	// listener" choice cmd/audit-admin's newPlatformHTTPMux already made for
	// AuditPlatformAdminService+ServiceOperatorService.
	serviceOperatorInterceptorOpt, err := observability.NewConnectOtelInterceptor("project-admin", otelconnect.WithTrustRemote())
	if err != nil {
		return err
	}
	// The internal listener's guards trust ForwardAuth's status headers, so a pod that
	// reaches it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "PROJECT_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	serviceOperatorServer := project.NewServiceOperatorServer()
	serviceOperatorRPC := connect.NewServer(serviceOperatorInterceptorOpt, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(serviceOperatorRPC, serviceOperatorServer)
	platformOpts := []project.PlatformOption{
		project.WithTaskReader(taskRepo, time.Now),
		project.WithDeletionTaskOperator(projectrepo.NewDeletionTaskRepository(pool)),
		project.WithDeletionStatusReader(projectrepo.NewDeletionTaskRepository(pool), project.NewIAMServiceRegistry(iamPlatformAdminClient)),
		project.WithDeletionSummaryReader(projectRepo),
		project.WithResourceExistenceChecker(project.NewResourceExistenceChecker(projectRepo, environmentRepo)),
		project.WithEnvironmentPlacementReader(environmentRepo),
		project.WithProjectOrganizationReader(projectRepo),
		project.WithOrganizationProjectLister(projectRepo),
		project.WithClusterLister(projectrepo.NewClusterRepository(pool)),
		project.WithClusterOperator(projectrepo.NewClusterRepository(pool)),
		project.WithConfiguredClusters(clusterList.IDs),
		project.WithQuotaReserver(projectrepo.NewQuotaRepository(pool)),
		project.WithPlatformAuditRecorder(auditRecorder),
	}
	if cfg.AlertmanagerURL != "" {
		platformOpts = append(platformOpts, project.WithAlertSource(project.NewAlertmanagerClient(cfg.AlertmanagerURL, nil)))
	}
	if cfg.DefaultClusterUnused {
		platformOpts = append(platformOpts, project.WithUnusedCluster(project.BundledClusterID))
	}
	platformServer, err := project.NewPlatformServer(projectService, projectService, platformOpts...)
	if err != nil {
		return fmt.Errorf("project-admin: wire ProjectPlatformAdminService: %w", err)
	}
	platformRPC := connect.NewServer(serviceOperatorInterceptorOpt, reverify, project.BindingInterceptor())
	projectv1connect.RegisterProjectPlatformAdminServiceHandler(platformRPC, platformServer)
	serviceOperatorMux := newServiceOperatorMux(serviceOperatorRPC, platformRPC)
	serviceOperatorHTTPServer := httpserve.NewServer(serviceOperatorMux)
	serviceOperatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "project-admin: ServiceOperatorService + ProjectPlatformAdminService HTTP listening (ADR-0029/ADR-0057: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "project-admin: HTTP listening", "addr", cfg.HTTPAddr)

	// The cascade loop stops before the pool closes: cascadeCtx is cancelled
	// as soon as the servers return, whether by SIGTERM or a listener failure.
	cascadeCtx, stopCascade := context.WithCancel(ctx)
	cascadeDone := make(chan struct{})
	go func() {
		defer close(cascadeDone)
		deletionCascade.Run(cascadeCtx, deletionCascadeInterval, logger)
	}()
	taskSweeper := project.NewTaskSweeper(project.TaskSweeperDeps{
		Tasks:         taskRepo,
		Environments:  environmentRepo,
		Deleter:       environmentService,
		Audit:         auditRecorder,
		Notifications: notificationRecorder,
		Locker:        projectrepo.NewTaskSweepLocker(pool),
		Agents:        project.NewIAMRevokedAgents(iamPlatformAdminClient),
		BeforeEnvironments: project.NewTaskResourceHook(project.TaskServicesBeforeEnvironments, serviceEnablementRepo,
			project.NewIAMTrustedServiceEndpointResolver(iamPlatformAdminClient), project.NewGRPCServiceOperatorNotifier(serviceOperatorDialer)),
		AfterEnvironments: project.NewTaskResourceHook(project.TaskServicesAfterEnvironments, serviceEnablementRepo,
			project.NewIAMTrustedServiceEndpointResolver(iamPlatformAdminClient), project.NewGRPCServiceOperatorNotifier(serviceOperatorDialer)),
	})
	sweeperDone := make(chan struct{})
	go func() {
		defer close(sweeperDone)
		taskSweeper.Run(cascadeCtx, taskSweepInterval, logger)
	}()
	activationDone := make(chan struct{})
	if cfg.Capacity.AutoActivate {
		clusterRepo := projectrepo.NewClusterRepository(pool)
		warnAboutActivationThresholds(cascadeCtx, clusterRepo, cfg.Capacity.ActivateBelow, logger)
		activator := &project.ClusterActivator{Store: clusterRepo, Audit: auditRecorder, Thresholds: cfg.Capacity.ActivateBelow,
			Configured: clusterList.IDs}
		go func() {
			defer close(activationDone)
			activator.Run(cascadeCtx, clusterActivationInterval, logger)
		}()
	} else {
		logger.InfoContext(ctx, "project-admin: automatic cluster activation is off (PROJECT_ADMIN_CAPACITY_AUTO_ACTIVATE)")
		close(activationDone)
	}
	provisioningDone := make(chan struct{})
	go func() {
		defer close(provisioningDone)
		projectService.RunProvisioningReconciler(cascadeCtx, provisioningInterval, logger)
	}()
	defer func() { <-provisioningDone }()
	if publishers.State != nil {
		stateRelay := project.NewStateRelay(projectRepo, publishers.State)
		relayDone := make(chan struct{})
		go func() {
			defer close(relayDone)
			stateRelay.Run(cascadeCtx, project.StateRelayInterval, project.StateReconcileInterval, logger)
		}()
		defer func() { <-relayDone }()
	}
	if publishers.Services != nil {
		servicesRelay := project.NewServicesRelay(serviceEnablementRepo, publishers.Services)
		servicesRelayDone := make(chan struct{})
		go func() {
			defer close(servicesRelayDone)
			servicesRelay.Run(cascadeCtx, project.StateRelayInterval, project.StateReconcileInterval, logger)
		}()
		defer func() { <-servicesRelayDone }()

		confirmer := project.NewEnablementConfirmer(serviceEnablementRepo,
			project.NewIAMAppliedServices(iamPlatformAdminClient), servicesRelay.Relay)
		confirmerDone := make(chan struct{})
		go func() {
			defer close(confirmerDone)
			confirmer.Run(cascadeCtx, logger)
		}()
		defer func() { <-confirmerDone }()
	}

	// Runs until ctx is cancelled (SIGTERM) or either listener fails, then
	// drains both; the deferred audit flush and observability shutdown run
	// only after that returns.
	serveErr := httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: serviceOperatorHTTPServer, Listener: serviceOperatorListener},
	)
	stopCascade()
	<-cascadeDone
	<-sweeperDone
	<-activationDone
	return serveErr
}
