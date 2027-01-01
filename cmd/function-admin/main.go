// Command function-admin is Function Service's process entrypoint
// (docs/design/function-design.md 2章). It serves FunctionService, a Connect handler that
// reads and writes Function and FunctionVersion CRDs directly in the workload
// cluster of the request's Environment (there is no database), plus
// ServiceOperatorService on a second internal-only listener. Turning a Function
// into Knative resources and routes is the Orchestrator's FunctionReconciler.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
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
	"github.com/lon9/minerva/proto/paas/function/v1/functionv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/function"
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
		logger.Error("function-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "function-admin",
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
	auditlog.AnnounceRecording(ctx, logger, "function-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "FUNCTION_ADMIN_AUDIT_WRITER_ADDR", "no Function events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "function-admin", shutdownAudit)

	var serviceOpts []function.Option
	if cfg.ProjectPlatformAdminAddr == "" {
		logger.InfoContext(ctx, "function-admin: function quota is off (FUNCTION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR is unset)")
	} else {
		platformClient, err := svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			projectv1.NewProjectPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial project platform admin: %w", err)
		}
		serviceOpts = append(serviceOpts, function.WithQuota(function.NewProjectQuotaReserver(platformClient)))
		go (&quotareport.Reporter{
			Kind: "function", ClusterIDs: clusters.ClusterIDs, Client: platformClient,
			Count: func(ctx context.Context) (map[string]int, error) {
				return quotareport.CountByProject(ctx, kube, &paasv1beta1.FunctionList{})
			},
		}).Run(ctx, quotareport.DefaultInterval, logger)
		logger.InfoContext(ctx, "function-admin: function quota is on")
	}
	if cfg.RegistryHost == "" {
		logger.InfoContext(ctx, "function-admin: DeployFunction is off (FUNCTION_ADMIN_REGISTRY_HOST is unset)")
	} else {
		serviceOpts = append(serviceOpts, function.WithBuildTrigger(build.NewService(kube,
			build.WithAllowedImageRegistries([]string{cfg.RegistryHost}),
			build.WithOwnRegistryHost(cfg.RegistryHost),
			build.WithEnvironmentArch(environments))))
		logger.InfoContext(ctx, "function-admin: DeployFunction is on")
	}
	service := function.NewService(kube, environments, serviceOpts...)
	serverOpts := []function.ServerOption{function.WithAuditRecorder(auditRecorder)}
	if cfg.InvokeAddr == "" {
		logger.InfoContext(ctx, "function-admin: InvokeFunction is off (FUNCTION_ADMIN_INVOKE_ADDR is unset)")
	} else {
		invoker, err := newInvoker(cfg)
		if err != nil {
			return err
		}
		serverOpts = append(serverOpts, function.WithInvoker(invoker))
		logger.InfoContext(ctx, "function-admin: InvokeFunction is on", "addr", cfg.InvokeAddr)
	}
	server := function.NewServer(service, authzClient, serverOpts...)

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("function-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor, clusterRouting)
	functionv1connect.RegisterFunctionServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("function-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "FUNCTION_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, function.NewServiceOperatorServer(iamPlatformAdmin))
	platformServer := connect.NewServer(operatorInterceptor, reverify, clusterRouting, function.BindingInterceptor())
	functionv1connect.RegisterFunctionPlatformServiceHandler(platformServer, function.NewPlatformServer(service))
	// ListFunctionsAcrossProjects carries no environment id and visits every cluster itself,
	// so it takes no clusterRouting.
	platformAdminServer := connect.NewServer(operatorInterceptor, reverify, function.BindingInterceptor())
	functionv1connect.RegisterFunctionPlatformAdminServiceHandler(platformAdminServer, function.NewPlatformAdminServer(function.NewAcrossProjectsLister(kube, clusters.ClusterIDs)))
	operatorHTTPServer := httpserve.NewServer(newServiceOperatorMux(operatorServer, platformServer, platformAdminServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "function-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "function-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newInvoker builds the client InvokeFunction uses. The system roots are kept
// and cfg.InvokeCAFile only adds to them.
func newInvoker(cfg config) (*function.HTTPInvoker, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.InvokeCAFile != "" {
		pem, err := os.ReadFile(cfg.InvokeCAFile)
		if err != nil {
			return nil, fmt.Errorf("read FUNCTION_ADMIN_INVOKE_CA_FILE: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("FUNCTION_ADMIN_INVOKE_CA_FILE %q holds no PEM certificate", cfg.InvokeCAFile)
		}
		tlsConfig.RootCAs = pool
	}
	return function.NewHTTPInvoker(cfg.InvokeAddr, tlsConfig), nil
}

// newHTTPMux serves the tenant FunctionService plus a /metrics scrape endpoint.
// It never routes ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newServiceOperatorMux serves ServiceOperatorService, FunctionPlatformService and
// FunctionPlatformAdminService and nothing else: no /metrics and no tenant
// FunctionService. All are guarded by platform status claims alone
// (trusted_system_service / is_operator), so they must stay off the public listener.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
