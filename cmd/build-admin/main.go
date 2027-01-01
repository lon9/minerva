// Command build-admin is Build Service's process entrypoint
// (docs/design/application-execution-design.md 2章). It serves BuildService, a Connect
// handler that creates and reads Build CRDs directly in the cluster (there is
// no database), plus ServiceOperatorService on a second internal-only
// listener. Running the build itself is the separate build-controller
// process's job.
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

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/usagesource"
	"github.com/lon9/minerva/proto/paas/build/v1/buildv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/build"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain and the audit flush.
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
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("build-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	if cfg.OwnRegistryHost == "" && len(cfg.AllowedImageRegistries) > 0 {
		// Without the platform registry's host, an existing_image on it cannot be
		// confined to the caller's project here; only build-controller checks.
		logger.Warn("build-admin: BUILD_ADMIN_REGISTRY_HOST unset; existing images on the platform registry are not scoped to the caller's project at CreateBuild")
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "build-admin",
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
	// kube sends each call to the workload cluster of the request's
	// Environment (ADR-0097); clusterRouting attaches that lookup to each
	// handler's context.
	kube := kubeclient.NewRouted(clusters)

	projectClient, err := svcauth.DialClient(ctx, cfg.ProjectAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		projectv1.NewProjectServiceClient)
	if err != nil {
		return fmt.Errorf("dial project service: %w", err)
	}
	granter, err := svcauth.DialClient(ctx, cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		iamv1.NewIamPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial iam platform admin: %w", err)
	}
	clusterRouting := kubeclient.NewClusterInterceptor(
		kubeclient.NewEnvironmentClusterLookup(envensure.NewProjectDirectory(projectClient)))
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "build-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "BUILD_ADMIN_AUDIT_WRITER_ADDR", "no Build events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "build-admin", shutdownAudit)

	serviceOpts := []build.ServiceOption{
		build.WithMaxTimeout(cfg.MaxBuildTimeout),
		build.WithMaxQueuedPerEnvironment(cfg.MaxQueuedPerEnvironment),
		build.WithAllowedImageRegistries(cfg.AllowedImageRegistries),
		build.WithOwnRegistryHost(cfg.OwnRegistryHost),
		build.WithEnvironmentArch(envensure.NewProjectDirectory(projectClient)),
	}
	var serverOpts []build.ServerOption
	if cfg.StoragePlatformAdminAddr != "" {
		storageClient, err := svcauth.DialClient(ctx, cfg.StoragePlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			storagev1.NewStoragePlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial storage platform admin: %w", err)
		}
		serviceOpts = append(serviceOpts, build.WithLogReader(build.NewS3LogStore(storageClient, cfg.LogsS3Endpoint)))
		serverOpts = append(serverOpts, build.WithSourceUploads(build.NewSourceStore(storageClient)))
	} else {
		logger.WarnContext(ctx, "build-admin: BUILD_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR is unset; GetBuildLogs is unavailable")
	}
	serviceOpts = append(serviceOpts, build.WithPodLogFollower(build.NewKubePodLogFollower(build.RoutedClientset(clusters))))
	serverOpts = append(serverOpts,
		build.WithAuditRecorder(auditRecorder), build.WithSharedRegistryImages(cfg.OwnRegistryHost),
		build.WithFollowLogs(kubeclient.NewEnvironmentClusterLookup(envensure.NewProjectDirectory(projectClient)), 0, 0))
	server := build.NewServer(build.NewService(kube, serviceOpts...), authzClient, serverOpts...)

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("build-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor, clusterRouting)
	buildv1connect.RegisterBuildServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("build-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "BUILD_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, build.NewServiceOperatorServer(granter))
	usageServer := connect.NewServer(operatorInterceptor, reverify, usagesource.BindingInterceptor())
	meteringv1connect.RegisterUsageSourceServiceHandler(usageServer, usagesource.NewServer(build.NewUsageSource(clusters, nil)))
	operatorHTTPServer := httpserve.NewServer(newServiceOperatorMux(operatorServer, usageServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "build-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "build-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newHTTPMux serves the tenant BuildService plus a /metrics scrape endpoint. It
// never routes ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newServiceOperatorMux serves ServiceOperatorService and the Metering
// UsageSourceService (ADR-0123) and nothing else: no /metrics and no tenant
// BuildService. Both are guarded by platform status claims alone
// (trusted_system_service), so they must stay off the public listener.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
