// Command application-admin is Application Service's process entrypoint
// (docs/design/application-execution-design.md 2章). It serves ApplicationService,
// a Connect handler that reads and writes Application CRDs directly in the
// cluster (there is no database), plus ServiceOperatorService on a second
// internal-only listener. The workloads an Application turns into are created
// by the separate orchestrator process.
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

	"connectrpc.com/connect/v2/connecthttp"

	"connectrpc.com/connect/v2"
	"connectrpc.com/otelconnect"
	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/githubapp"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/quotareport"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/pkg/usagesource"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/application/githubcred"
	"github.com/lon9/minerva/services/application/webhook"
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
		logger.Error("application-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "application-admin",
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
	clusterRouting := kubeclient.NewClusterInterceptor(
		kubeclient.NewEnvironmentClusterLookup(envensure.NewProjectDirectory(projectClient)))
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
	auditlog.AnnounceRecording(ctx, logger, "application-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "APPLICATION_ADMIN_AUDIT_WRITER_ADDR", "no Application events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "application-admin", shutdownAudit)

	var (
		serviceOpts []application.Option
		deleterOpts []application.EnvironmentDeleterOption
	)
	if cfg.WebhookSecretNamespace == "" {
		logger.InfoContext(ctx, "application-admin: webhook secrets are off (APPLICATION_ADMIN_WEBHOOK_SECRET_NAMESPACE is unset); RotateWebhookSecret is refused")
	} else {
		secretStore := webhook.NewSecretStore(kube, cfg.WebhookSecretNamespace)
		serviceOpts = append(serviceOpts, application.WithWebhookSecrets(secretStore))
		deleterOpts = append(deleterOpts, application.WithEnvironmentWebhookSecrets(secretStore))
		logger.InfoContext(ctx, "application-admin: webhook secrets are on", "namespace", cfg.WebhookSecretNamespace)
	}
	var (
		platformClient projectv1.ProjectPlatformAdminServiceClient
		volumeOpts     = []application.VolumeOption{application.WithVolumeRWX(cfg.VolumeRWXEnabled)}
	)
	if cfg.ProjectPlatformAdminAddr == "" {
		logger.InfoContext(ctx, "application-admin: orphan report and application quota are off (APPLICATION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR is unset)")
	} else {
		platformClient, err = svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			projectv1.NewProjectPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial project platform admin: %w", err)
		}
		quota := application.NewProjectQuotaReserver(platformClient)
		serviceOpts = append(serviceOpts, application.WithQuota(quota))
		deleterOpts = append(deleterOpts, application.WithEnvironmentQuota(quota),
			application.WithEnvironmentFunctionQuota(function.NewProjectQuotaReserver(platformClient)),
			application.WithEnvironmentVolumeQuota(quota))
		volumeOpts = append(volumeOpts, application.WithVolumeQuota(quota), application.WithVolumeTaskChecker(taskowner.NewChecker(platformClient)))
		for _, reporter := range quotaReporters(kube, clusters.ClusterIDs, platformClient) {
			go reporter.Run(ctx, quotareport.DefaultInterval, logger)
		}
		logger.InfoContext(ctx, "application-admin: application quota is on")
	}
	service := application.NewService(kube, envensure.NewProjectDirectory(projectClient), serviceOpts...)

	// The Operator-facing orphan list needs the same Project Service link as the
	// periodic report, so without it the RPC answers FAILED_PRECONDITION.
	platformAdminServer := application.NewPlatformAdminServer(nil)
	if platformClient != nil {
		gauge, err := application.NewOrphanGauge(otel.Meter(application.OTelMeterName))
		if err != nil {
			return err
		}
		reporter := application.NewOrphanReporter(kube, application.NewProjectMissingFinder(platformClient),
			application.WithOrphanClusters(clusters.ClusterIDs))
		platformAdminServer = application.NewPlatformAdminServer(reporter)
		go application.RunOrphanReport(ctx, reporter, gauge, cfg.OrphanReportInterval, logger)
		logger.InfoContext(ctx, "application-admin: orphan report is on", "interval", cfg.OrphanReportInterval)
	}
	jobService := application.NewJobService(kube, envensure.NewProjectDirectory(projectClient))
	volumeService := application.NewVolumeService(kube, envensure.NewProjectDirectory(projectClient), volumeOpts...)
	var githubAppOpts []application.GitHubAppOption
	if platformClient != nil {
		githubAppOpts = append(githubAppOpts, application.WithDeletionCheck(application.NewProjectDeletionStateChecker(platformClient)))
	}
	githubApp, err := newGitHubAppService(ctx, cfg, clusters, logger, githubAppOpts...)
	if err != nil {
		return err
	}
	var gitCredentialOpts []application.GitCredentialOption
	if githubApp != nil {
		gitCredentialOpts = append(gitCredentialOpts, application.WithGitHubRepositories(githubApp))
	}
	gitCredentialService := application.NewGitCredentialService(kube, envensure.NewProjectDirectory(projectClient), gitCredentialOpts...)
	serverOpts := []application.ServerOption{application.WithAuditRecorder(auditRecorder),
		application.WithJobs(jobService), application.WithVolumes(volumeService), application.WithGitCredentials(gitCredentialService)}
	environments := envensure.New(kube, envensure.NewProjectDirectory(projectClient))
	platformOpts := []application.PlatformOption{
		application.WithEnvironmentStatus(environments),
		application.WithEnvironmentSuspend(environments),
		// IAM confirms a Job is the Project's before it binds the Job's workload identity (ADR-0085).
		application.WithJobOwnership(jobService),
		// GitHub token issuances, refusals and failures reach the audit trail (IMP-70).
		application.WithPlatformAuditRecorder(auditRecorder),
		// Registry asks before it deletes an image; every workload cluster is searched (clusters
		// is the same registry the Environment deleter above visits).
		application.WithImageUsage(application.NewImageUsageFinder(kube, application.WithImageClusters(clusters.ClusterIDs))),
	}
	if githubApp != nil {
		serverOpts = append(serverOpts, application.WithGitHubApp(githubApp))
		platformOpts = append(platformOpts, application.WithGitHubTokens(gitCredentialService, githubApp))
	}
	server := application.NewServer(service, authzClient, serverOpts...)

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("application-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor, clusterRouting)
	applicationv1connect.RegisterApplicationServiceHandler(serviceServer, server)
	jobServer := connect.NewServer(serviceInterceptor, clusterRouting)
	applicationv1connect.RegisterJobServiceHandler(jobServer, server)
	volumeServer := connect.NewServer(serviceInterceptor, clusterRouting)
	applicationv1connect.RegisterVolumeServiceHandler(volumeServer, server)
	gitCredentialServer := connect.NewServer(serviceInterceptor, clusterRouting)
	applicationv1connect.RegisterGitCredentialServiceHandler(gitCredentialServer, server)
	githubAppServer := connect.NewServer(serviceInterceptor, clusterRouting)
	applicationv1connect.RegisterGitHubAppServiceHandler(githubAppServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer, jobServer, volumeServer, gitCredentialServer, githubAppServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("application-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	environmentDeleter := application.NewEnvironmentDeleter(kube, deleterOpts...)
	operatorOpts := []application.ServiceOperatorOption{
		application.WithEnvironmentDeleter(environmentDeleter),
		application.WithTaskPurger(volumeService),
		application.WithProjectDeleter(application.NewProjectEnvironmentDeleter(kube, environmentDeleter)),
	}
	if githubApp != nil {
		operatorOpts = append(operatorOpts, application.WithGitHubInstallationUnlinker(githubApp))
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "APPLICATION_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, clusterRouting, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, application.NewServiceOperatorServer(iamPlatformAdmin, operatorOpts...))
	platformServer := connect.NewServer(operatorInterceptor, reverify, clusterRouting, application.BindingInterceptor())
	applicationv1connect.RegisterApplicationPlatformServiceHandler(platformServer, application.NewPlatformServer(service, platformOpts...))
	// No clusterRouting: ListOrphanedResources carries no project/environment id,
	// and the reporter picks each cluster itself.
	platformAdminRPC := connect.NewServer(operatorInterceptor, reverify, application.BindingInterceptor())
	applicationv1connect.RegisterApplicationPlatformAdminServiceHandler(platformAdminRPC, platformAdminServer)
	usageServer := connect.NewServer(operatorInterceptor, reverify, usagesource.BindingInterceptor())
	meteringv1connect.RegisterUsageSourceServiceHandler(usageServer, usagesource.NewServer(application.NewVolumeUsageSource(clusters, nil)))
	operatorHTTPServer := httpserve.NewServer(newServiceOperatorMux(operatorServer, platformServer, platformAdminRPC, usageServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "application-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "application-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newHTTPMux serves the tenant ApplicationService, JobService, GitCredentialService and GitHubAppService plus a
// /metrics scrape endpoint. It never routes ServiceOperatorService.
func newHTTPMux(service, job, volume, gitCredential, githubApp *connect.Server) *http.ServeMux {
	mux := observability.NewConnectServiceMux(service)
	for _, server := range []*connect.Server{job, volume, gitCredential, githubApp} {
		connecthttp.Mount(mux, server)
	}
	return mux
}

// newGitHubAppService builds the GitHub App service when the App is configured
// (ADR-0121); nil leaves only plain Git credentials. GitHubInstallation objects
// live in this process's own cluster, outside every tenant Namespace; a
// workload cluster's credentials are found through the registry.
func newGitHubAppService(ctx context.Context, cfg config, clusters *kubeclient.Registry, logger *slog.Logger, opts ...application.GitHubAppOption) (*application.GitHubAppService, error) {
	if cfg.GitHubApp == nil {
		logger.InfoContext(ctx, "application-admin: GitHub App is off (APPLICATION_ADMIN_GITHUB_APP_* is unset); GitHubAppService and github-app credentials answer FAILED_PRECONDITION")
		return nil, nil
	}
	api, clientSecret, err := newGitHubAppClient(ctx, cfg.GitHubApp, secretref.NewResolver())
	if err != nil {
		return nil, err
	}
	platformKube, err := kubeclient.New()
	if err != nil {
		return nil, fmt.Errorf("application-admin: platform cluster client: %w", err)
	}
	logger.InfoContext(ctx, "application-admin: GitHub App is on", "app_id", cfg.GitHubApp.AppID, "slug", cfg.GitHubApp.Slug, "namespace", cfg.GitHubApp.InstallationsNamespace)
	return application.NewGitHubAppService(platformKube, cfg.GitHubApp.InstallationsNamespace, api, githubapp.NewStateSigner(clientSecret), githubcred.NewFinder(clusters), opts...), nil
}

// newServiceOperatorMux serves the internal-only listener: ServiceOperatorService
// (ADR-0029), ApplicationPlatformService and the Operator-only
// ApplicationPlatformAdminService and the Metering UsageSourceService (ADR-0176), and nothing else - no /metrics and no tenant
// ApplicationService. All four are guarded by platform status claims alone
// (trusted_system_service / is_operator), so they must stay off the public
// listener.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
