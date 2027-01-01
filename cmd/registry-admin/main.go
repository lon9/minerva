// Command registry-admin is Container Registry's process entrypoint
// (docs/design/container-registry-design.md 2章). It serves the Docker Registry v2
// token endpoint that zot delegates bearer authentication to, and
// ServiceOperatorService on a second internal-only listener. It keeps no
// database or CRDs: zot itself is the source of truth.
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
	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/pkg/usagesource"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	"github.com/lon9/minerva/proto/paas/registry/v1/registryv1connect"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/registry"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain and the audit flush.
const observabilityFlushTimeout = 5 * time.Second

// hydraRequestTimeout bounds the client_credentials exchange, so a stalled Hydra
// cannot pin a goroutine per docker login.
const hydraRequestTimeout = 5 * time.Second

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
		logger.Error("registry-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "registry-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	issuer, err := newTokenIssuer(cfg)
	if err != nil {
		return err
	}
	verifier, err := tokenverify.NewJWKSVerifier(ctx, cfg.JWKSURL, cfg.JWTIssuer, cfg.JWTAudience)
	if err != nil {
		return fmt.Errorf("build access token verifier: %w", err)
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
	auditlog.AnnounceRecording(ctx, logger, "registry-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "REGISTRY_ADMIN_AUDIT_WRITER_ADDR", "no token issuance is recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "registry-admin", shutdownAudit)

	if cfg.StoragePlatformAdminAddr == "" {
		logger.InfoContext(ctx, "registry-admin: system bucket creation is off (REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR is unset); create sys-registry-blobs for zot yourself")
	} else {
		storageClient, err := svcauth.DialClient(ctx, cfg.StoragePlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			storagev1.NewStoragePlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial storage platform admin: %w", err)
		}
		// Best effort with retry: Storage being down must not stop registry-admin
		// from starting (ADR-0092 Decision 9).
		go registry.NewBucketEnsurer(storageClient, logger).Run(ctx)
	}

	var projectAgents registry.ProjectAgentResolver
	// projectAgentGranter stays a true nil interface when IAM is not configured,
	// so enabling the service then fails explicitly (svcoperator.GrantRolesToProjectAgent).
	var projectAgentGranter registry.RoleGranter
	if cfg.IAMPlatformAdminAddr != "" {
		iamClient, err := svcauth.DialClient(ctx, cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			iamv1.NewIamPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial iam platform admin: %w", err)
		}
		projectAgents = registry.NewIAMProjectAgentResolver(iamClient)
		projectAgentGranter = iamClient
		logger.InfoContext(ctx, "registry-admin: kubelet pull by Pod ServiceAccount token is on", "basic_username", registry.ProjectAgentUsername)
	}

	repositoryOpts := []registry.RepositoryServerOption{
		registry.WithRepositoryAuditRecorder(auditRecorder), registry.WithRepositoryLogger(logger)}
	if cfg.ApplicationPlatformAddr == "" {
		logger.InfoContext(ctx, "registry-admin: deleting an image is not checked against running Releases (REGISTRY_ADMIN_APPLICATION_PLATFORM_ADDR is unset)")
	} else {
		applicationClient, err := svcauth.DialClient(ctx, cfg.ApplicationPlatformAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			applicationv1.NewApplicationPlatformServiceClient)
		if err != nil {
			return fmt.Errorf("dial application platform: %w", err)
		}
		repositoryOpts = append(repositoryOpts, registry.WithImageUsage(registry.NewApplicationImageUsage(applicationClient)))
	}

	tokenHandler := registry.NewTokenHandler(registry.TokenHandlerConfig{
		Service:       cfg.TokenService,
		Realm:         cfg.TokenRealm,
		Authenticator: registry.NewAuthenticator(verifier, registry.NewHydraExchanger(cfg.HydraPublicURL, cfg.JWTAudience, &http.Client{Timeout: hydraRequestTimeout})),
		Authorizer:    registry.NewAuthorizer(authzClient, logger),
		Issuer:        issuer,
		Audit:         auditRecorder,
		Logger:        logger,

		ProjectAgents:      projectAgents,
		OnDeniedSuppressed: registry.NewDeniedSuppressedCounter(otel.Meter(registry.OTelMeterName)),
	})
	httpServer := httpserve.NewServer(newHTTPMux(tokenHandler))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("registry-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	zotClient, err := registry.NewZotClient(cfg.ZotURL, issuer, nil)
	if err != nil {
		_ = listener.Close()
		return err
	}
	usage := registry.NewUsageCollector(zotClient, logger)
	if err := usage.Register(otel.Meter(registry.OTelMeterName)); err != nil {
		_ = listener.Close()
		return err
	}
	go usage.Run(ctx, registry.UsageRefreshInterval)
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69). The same
	// verifier already checks the token endpoint's callers.
	reverify := caller.ReverifyInterceptor(verifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, registry.NewServiceOperatorServer(registry.NewProjectPurger(zotClient), projectAgentGranter))
	apiServer := connect.NewServer(operatorInterceptor)
	registryv1connect.RegisterRegistryServiceHandler(apiServer, registry.NewRepositoryServer(zotClient, authzClient, repositoryOpts...))
	apiHTTPServer := httpserve.NewServer(newAPIMux(apiServer))
	apiListener, err := net.Listen("tcp4", cfg.APIHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.APIHTTPAddr, err)
	}
	usageServer := connect.NewServer(operatorInterceptor, reverify, usagesource.BindingInterceptor())
	meteringv1connect.RegisterUsageSourceServiceHandler(usageServer, usagesource.NewServer(usagesource.NewSnapshotBackend(registry.RegistryStorageMeter, "bytes", usage.Latest)))
	operatorHTTPServer := httpserve.NewServer(newInternalMux(operatorServer, usageServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		_ = apiListener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "registry-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "registry-admin: token endpoint HTTP listening", "addr", cfg.HTTPAddr)
	logger.InfoContext(ctx, "registry-admin: RegistryService HTTP listening (behind Traefik JWT ForwardAuth)", "addr", cfg.APIHTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: apiHTTPServer, Listener: apiListener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newTokenIssuer loads the signing key from its mounted K8s Secret file.
func newTokenIssuer(cfg config) (*registry.TokenIssuer, error) {
	pemBytes, err := os.ReadFile(cfg.SigningKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read signing key %s: %w", cfg.SigningKeyPath, err)
	}
	key, err := registry.ParseSigningKey(pemBytes)
	if err != nil {
		return nil, err
	}
	return registry.NewTokenIssuer(registry.TokenIssuerConfig{
		Key: key, Issuer: cfg.TokenIssuer, Service: cfg.TokenService, TTL: cfg.TokenTTL,
	})
}

// newHTTPMux serves the Docker token endpoint and nothing else. Any docker
// client can reach this listener, so it carries neither /metrics nor
// ServiceOperatorService.
func newHTTPMux(tokenHandler http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/token", tokenHandler)
	return mux
}

// newInternalMux serves ServiceOperatorService and the Metering
// UsageSourceService (ADR-0123) plus the /metrics scrape endpoint. Both
// services are guarded by platform status claims alone (trusted_system_service),
// so the mux must stay off the public listener.
func newInternalMux(servers ...*connect.Server) *http.ServeMux {
	mux := observability.NewConnectInternalMux(servers...)
	mux.Handle("/metrics", observability.MetricsHandler())
	return mux
}

// newAPIMux serves RegistryService and nothing else. It is reached through
// Traefik's JWT ForwardAuth (the handlers trust its identity headers), so the
// token endpoint and ServiceOperatorService must never be mounted on it.
func newAPIMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(server)
}
