// Command workloadobs-admin is Workload Observability Service's process
// entrypoint (docs/design/workload-observability-design.md 2章). It serves
// WorkloadObservabilityService, a Connect handler that reads a workload's logs
// and fixed metric series from the VictoriaLogs and Prometheus of the workload
// cluster its Environment lives on (through that cluster's apiserver service
// proxy, ADR-0099), plus ServiceOperatorService on a second internal-only
// listener. It has no database and no controller.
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
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/proto/paas/workloadobs/v1/workloadobsv1connect"
	"github.com/lon9/minerva/services/workloadobs"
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
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("workloadobs-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "workloadobs-admin",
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
	transport := workloadobs.NewRegistryTransport(clusters)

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
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "workloadobs-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "WORKLOADOBS_ADMIN_AUDIT_WRITER_ADDR", "no denied access attempts are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "workloadobs-admin", shutdownAudit)

	var verifierOpts []workloadobs.ServerOption
	if cfg.ApplicationPlatformAddr != "" {
		applications, err := svcauth.DialClient(ctx, cfg.ApplicationPlatformAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			applicationv1.NewApplicationPlatformServiceClient)
		if err != nil {
			return fmt.Errorf("dial application platform: %w", err)
		}
		functions, err := svcauth.DialClient(ctx, cfg.FunctionPlatformAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			functionv1.NewFunctionPlatformServiceClient)
		if err != nil {
			return fmt.Errorf("dial function platform: %w", err)
		}
		verifierOpts = append(verifierOpts, workloadobs.WithWorkloadVerifier(workloadobs.NewPlatformVerifier(applications, functions)))
	} else {
		logger.Warn("workloadobs-admin: workload existence check is off; an unknown Application or Function reads as an empty result",
			"env", "WORKLOADOBS_ADMIN_APPLICATION_PLATFORM_ADDR")
	}

	prometheus := workloadobs.NewPrometheus(transport, cfg.Prometheus)
	server := workloadobs.NewServer(
		authzClient,
		kubeclient.NewEnvironmentClusterLookup(envensure.NewProjectDirectory(projectClient)),
		workloadobs.NewVictoriaLogs(transport, cfg.VictoriaLogs),
		prometheus,
		append([]workloadobs.ServerOption{
			workloadobs.WithLimits(cfg.Limits),
			workloadobs.WithLogger(logger),
			workloadobs.WithAuditRecorder(auditRecorder),
			workloadobs.WithShutdownContext(ctx),
		}, verifierOpts...)...,
	)

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("workloadobs-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor)
	workloadobsv1connect.RegisterWorkloadObservabilityServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("workloadobs-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "WORKLOADOBS_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, workloadobs.NewServiceOperatorServer(iamPlatformAdmin))
	usageServer := connect.NewServer(operatorInterceptor, reverify, usagesource.BindingInterceptor())
	meteringv1connect.RegisterUsageSourceServiceHandler(usageServer, usagesource.NewServer(workloadobs.NewComputeUsageSource(prometheus, clusters)))
	operatorHTTPServer := httpserve.NewServer(newServiceOperatorMux(operatorServer, usageServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "workloadobs-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "workloadobs-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newHTTPMux serves the tenant WorkloadObservabilityService plus a /metrics
// scrape endpoint. It never routes ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newServiceOperatorMux serves ServiceOperatorService and the Metering
// UsageSourceService (ADR-0123) and nothing else: no /metrics and no tenant
// service. Both are guarded by platform status claims alone
// (trusted_system_service), so they must stay off the public listener.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
