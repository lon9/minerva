// Command database-admin is Database Service's process entrypoint
// (docs/design/database-service-design.md 2章). It serves DatabaseService, a Connect handler that reads
// and writes Database CRDs directly in the workload cluster of the request's Environment (there
// is no database), plus ServiceOperatorService and the Operator-only DatabasePlatformAdminService
// on a second internal-only listener. Turning a Database into a CloudNativePG Cluster is the
// Orchestrator's DatabaseReconciler.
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

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/quotareport"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/usagesource"
	"github.com/lon9/minerva/proto/paas/database/v1/databasev1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/workloadobs"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs last, after the
// drain and the audit flush.
const observabilityFlushTimeout = 5 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Restore default signal handling after the first signal so a second Ctrl-C during a slow
	// drain kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("database-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "database-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	clusters, err := kubeclient.StartRegistryFromEnv(ctx, os.Getenv, logger)
	if err != nil {
		return err
	}
	// kube sends each call to the workload cluster of the request's Environment (ADR-0097);
	// clusterRouting attaches that lookup to each handler's context.
	kube := kubeclient.NewRouted(clusters)

	projectClient, err := svcauth.DialClient(ctx, cfg.ProjectAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		projectv1.NewProjectServiceClient)
	if err != nil {
		return fmt.Errorf("dial project service: %w", err)
	}
	iamPlatformAdmin, err := svcauth.DialClient(ctx, cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		iamv1.NewIamPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial iam platform admin: %w", err)
	}
	environments := envensure.NewProjectDirectory(projectClient)
	clusterRouting := kubeclient.NewClusterInterceptor(
		kubeclient.NewEnvironmentClusterLookup(environments))
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "database-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "DATABASE_ADMIN_AUDIT_WRITER_ADDR", "no Database events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "database-admin", shutdownAudit)

	serviceOpts := []database.Option{database.WithLimits(cfg.Limits),
		database.WithProjectCluster(projectCluster(projectClient))}
	if cfg.StorageClass != "" {
		serviceOpts = append(serviceOpts, database.WithStorageClass(cfg.StorageClass))
	}
	if cfg.ProjectPlatformAdminAddr == "" {
		logger.InfoContext(ctx, "database-admin: database quota is off (DATABASE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR is unset)")
	} else {
		platformClient, err := svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			projectv1.NewProjectPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial project platform admin: %w", err)
		}
		serviceOpts = append(serviceOpts, database.WithQuota(database.NewProjectQuotaReserver(platformClient)))
		go (&quotareport.Reporter{
			Kind: "database", ClusterIDs: clusters.ClusterIDs, Client: platformClient,
			Count: func(ctx context.Context) (map[string]int, error) {
				return quotareport.CountByProject(ctx, kube, &paasv1beta1.DatabaseList{})
			},
		}).Run(ctx, quotareport.DefaultInterval, logger)
		logger.InfoContext(ctx, "database-admin: database quota is on")
	}
	if cfg.UsageEnabled {
		prometheus := workloadobs.NewPrometheus(workloadobs.NewRegistryTransport(clusters), cfg.Prometheus)
		serviceOpts = append(serviceOpts, database.WithUsageSource(database.NewPrometheusUsage(prometheus)))
		logger.InfoContext(ctx, "database-admin: usage metrics are on")
	} else {
		logger.InfoContext(ctx, "database-admin: GetUsage is unavailable (DATABASE_ADMIN_USAGE_ENABLED is not true)")
	}
	var projectDeleterOpts []database.ProjectDatabaseDeleterOption
	if cfg.StoragePlatformAdminAddr == "" {
		logger.WarnContext(ctx, "database-admin: deleted Databases' backups are not removed (DATABASE_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR is unset)")
	} else {
		storageClient, err := svcauth.DialClient(ctx, cfg.StoragePlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			storagev1.NewStoragePlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial storage platform admin: %w", err)
		}
		cleaner := database.NewBackupCleaner(storageClient)
		serviceOpts = append(serviceOpts, database.WithBackupCleaner(cleaner))
		projectDeleterOpts = append(projectDeleterOpts, database.WithProjectBackupCleaner(cleaner))
		logger.InfoContext(ctx, "database-admin: deleted Databases' backups are removed through Storage lifecycle rules")
	}
	service := database.NewService(kube, environments, serviceOpts...)
	server := database.NewServer(service, authzClient, database.WithAuditRecorder(auditRecorder))

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("database-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor, clusterRouting)
	databasev1connect.RegisterDatabaseServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason documented in
	// cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("database-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "DATABASE_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, clusterRouting, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, database.NewServiceOperatorServer(iamPlatformAdmin,
		database.WithProjectDeleter(database.NewProjectDatabaseDeleter(kube, projectDeleterOpts...)),
		// OnEnvironmentDeleted names an Environment, so clusterRouting sends it to that
		// Environment's workload cluster (ADR-0097).
		database.WithEnvironmentDeleter(service)))
	// clusterRouting routes ForceStopDatabase, which names an Environment;
	// ListDatabasesAcrossProjects carries no environment id and visits every cluster itself.
	platformAdminServer := connect.NewServer(operatorInterceptor, reverify, clusterRouting, database.BindingInterceptor())
	databasev1connect.RegisterDatabasePlatformAdminServiceHandler(platformAdminServer, database.NewPlatformAdminServer(database.NewAcrossProjectsLister(kube, clusters.ClusterIDs), service,
		database.WithPlatformAuditRecorder(auditRecorder)))
	usageServer := connect.NewServer(operatorInterceptor, reverify, usagesource.BindingInterceptor())
	meteringv1connect.RegisterUsageSourceServiceHandler(usageServer, usagesource.NewServer(database.NewMeteringUsageSource(clusters, nil)))
	operatorHTTPServer := httpserve.NewServer(newServiceOperatorMux(operatorServer, platformAdminServer, usageServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "database-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "database-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newHTTPMux serves the tenant DatabaseService plus a /metrics scrape endpoint. It never routes
// ServiceOperatorService or the Operator-only service.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newServiceOperatorMux serves ServiceOperatorService and the Operator-only
// DatabasePlatformAdminService and the Metering UsageSourceService (ADR-0123) and nothing else:
// no /metrics and no tenant DatabaseService. All are guarded by platform status claims alone
// (trusted_system_service / is_operator), so they must stay off the public listener.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}

// projectCluster reads a Project's workload cluster off any of its
// Environments: they all run on the one the Project was placed on (ADR-0097),
// and listing them needs only the role database-admin already holds.
func projectCluster(projects projectv1.ProjectServiceClient) database.ProjectClusterLookup {
	return func(ctx context.Context, projectID string) (string, error) {
		resp, err := projects.ListEnvironments(ctx, &projectv1.ListEnvironmentsRequest{ProjectId: projectID})
		if err != nil {
			return "", err
		}
		envs := resp.GetEnvironments()
		if len(envs) == 0 {
			return "", nil
		}
		if envs[0].GetClusterId() == "" {
			return "", fmt.Errorf("project service returned no cluster for environment %s", envs[0].GetEnvironmentId())
		}
		return envs[0].GetClusterId(), nil
	}
}
