// Command kv-admin is KV Service's process entrypoint (docs/design/kv-service-design.md). It
// serves KVService, a Connect handler that reads and writes KVStore CRDs (and their Secrets)
// directly in the workload cluster of the request's Environment (there is no database), plus
// ServiceOperatorService on a second internal-only listener. Turning a KVStore into a Valkey
// Deployment is the Orchestrator's KVStoreReconciler.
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
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/kv/v1/kvv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/kv"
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
		logger.Error("kv-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "kv-admin",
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
	auditlog.AnnounceRecording(ctx, logger, "kv-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "KV_ADMIN_AUDIT_WRITER_ADDR", "no KVStore events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "kv-admin", shutdownAudit)

	serviceOpts := []kv.Option{kv.WithLimits(cfg.Limits)}
	if cfg.ProjectPlatformAdminAddr == "" {
		logger.InfoContext(ctx, "kv-admin: kv quota is off (KV_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR is unset)")
	} else {
		platformClient, err := svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			projectv1.NewProjectPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial project platform admin: %w", err)
		}
		serviceOpts = append(serviceOpts, kv.WithQuota(kv.NewProjectQuotaReserver(platformClient)))
		go (&quotareport.Reporter{
			Kind: "kv", ClusterIDs: clusters.ClusterIDs, Client: platformClient,
			Count: func(ctx context.Context) (map[string]int, error) {
				return quotareport.CountByProject(ctx, kube, &paasv1beta1.KVStoreList{})
			},
		}).Run(ctx, quotareport.DefaultInterval, logger)
		logger.InfoContext(ctx, "kv-admin: kv quota is on")
	}
	service := kv.NewService(kube, environments, serviceOpts...)
	server := kv.NewServer(service, authzClient, kv.WithAuditRecorder(auditRecorder))

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("kv-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor, clusterRouting)
	kvv1connect.RegisterKVServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason documented in
	// cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("kv-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listener's guards trust ForwardAuth's status headers, so a pod that reaches
	// it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "KV_ADMIN", os.Getenv)
	if err != nil {
		_ = listener.Close()
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, clusterRouting, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, kv.NewServiceOperatorServer(iamPlatformAdmin,
		kv.WithProjectDeleter(kv.NewProjectKVDeleter(kube)),
		kv.WithEnvironmentDeleter(service)))
	operatorHTTPServer := httpserve.NewServer(observability.NewConnectInternalMux(operatorServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "kv-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "kv-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newHTTPMux serves the tenant KVService plus a /metrics scrape endpoint. It never routes
// ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}
