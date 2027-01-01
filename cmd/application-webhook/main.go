// Command application-webhook receives Git push webhooks and creates Builds
// from them (ADR-0084). It is a separate process from application-admin so the
// one publicly reachable, unauthenticated-by-JWT endpoint has the smallest
// possible surface: it authenticates every request by the Application's own
// webhook secret and can do nothing but create a Build.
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

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/services/application/githubcred"
	"github.com/lon9/minerva/services/application/webhook"
	"github.com/lon9/minerva/services/build"
)

const (
	observabilityFlushTimeout = 5 * time.Second
	auditShutdownTimeout      = 10 * time.Second
	// auditActorID is the actor recorded for every webhook Build.
	auditActorID = "application-webhook"
)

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
		logger.Error("application-webhook: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "application-webhook",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// Every workload cluster (ADR-0097). The webhook URL carries only the
	// Application ID, so the Application's cluster is found by asking each one
	// and every later call (secret, Builds) is routed there.
	clusters, err := kubeclient.StartRegistryFromEnv(ctx, os.Getenv, logger)
	if err != nil {
		return err
	}
	kube := kubeclient.NewRouted(clusters)
	recorder, shutdownAudit, err := auditlog.Connect(ctx, auditlog.SenderConfig{
		WriterAddr:    cfg.AuditWriterAddr,
		SourceService: cfg.AuditSourceService,
		TokenURL:      cfg.HydraTokenURL,
		ClientID:      cfg.HydraClientID,
		ClientSecret:  cfg.HydraClientSecret,
		Logger:        logger,
	})
	if err != nil {
		return err
	}
	if cfg.AuditWriterAddr == "" {
		logger.InfoContext(ctx, "application-webhook: audit recording is off (APPLICATION_WEBHOOK_AUDIT_WRITER_ADDR is unset); no webhook Builds are recorded")
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditShutdownTimeout)
		defer cancel()
		if err := shutdownAudit(shutdownCtx); err != nil {
			logger.ErrorContext(ctx, "application-webhook: audit client shutdown; queued events may be lost", "error", err)
		}
	}()

	var buildOpts []build.ServiceOption
	if cfg.MaxQueuedPerEnvironment > 0 {
		buildOpts = append(buildOpts, build.WithMaxQueuedPerEnvironment(cfg.MaxQueuedPerEnvironment))
	}
	githubApp, err := newGitHubAppWebhook(ctx, cfg, clusters, logger)
	if err != nil {
		return err
	}
	handler := webhook.NewHandler(webhook.Config{
		GitHubApp:        githubApp,
		Applications:     webhook.NewClusterApplications(clusters),
		Secrets:          webhook.NewSecretStore(kube, cfg.SecretNamespace),
		Builds:           build.NewService(kube, buildOpts...),
		MaxBodyBytes:     cfg.MaxBodyBytes,
		OnBuildTriggered: webhook.AuditTriggered(recorder, auditActorID),
		Logger:           logger,
	})

	mux := observability.NewServiceMux("/webhooks/", handler)
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "application-webhook: listening", "addr", listener.Addr().String())
	return httpserve.Serve(ctx, httpserve.NewServer(mux), listener, cfg.ShutdownTimeout)
}

// newGitHubAppWebhook wires /webhooks/github-app when the App's webhook secret is
// configured (ADR-0121); nil leaves the endpoint unrouted. The secret reference
// must resolve at startup.
func newGitHubAppWebhook(ctx context.Context, cfg config, clusters *kubeclient.Registry, logger *slog.Logger) (*webhook.GitHubAppConfig, error) {
	if cfg.GitHubApp == nil {
		logger.InfoContext(ctx, "application-webhook: GitHub App webhook is off (APPLICATION_WEBHOOK_GITHUB_APP_* is unset); /webhooks/github-app is not served")
		return nil, nil
	}
	secret, err := secretref.NewResolver().Resolve(ctx, cfg.GitHubApp.WebhookSecretRef)
	if err != nil {
		return nil, fmt.Errorf("application-webhook: GitHub App webhook secret: %w", err)
	}
	platformKube, err := kubeclient.New()
	if err != nil {
		return nil, fmt.Errorf("application-webhook: platform cluster client: %w", err)
	}
	logger.InfoContext(ctx, "application-webhook: GitHub App webhook is on", "namespace", cfg.GitHubApp.InstallationsNamespace)
	return &webhook.GitHubAppConfig{
		Secret:        []byte(secret),
		Credentials:   githubcred.NewFinder(clusters),
		Applications:  webhook.NewClusterCredentialApplications(clusters),
		Installations: webhook.NewKubeGitHubInstallations(platformKube, cfg.GitHubApp.InstallationsNamespace),
	}, nil
}
