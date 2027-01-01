// Command ai-admin is AI Service's process entrypoint
// (docs/design/ai-service-design.md). It serves AiService (tenant credential RPCs)
// and AiOperatorService (the operator's own credential) on one listener
// behind Traefik, and ServiceOperatorService on a second internal-only
// listener. `ai-admin rotate-secret-key` re-encrypts the stored API keys under
// the active master key.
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
	"connectrpc.com/connect/v2/connecthttp"

	"connectrpc.com/otelconnect"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/pkg/secretref"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/proto/paas/ai/v1/aiv1connect"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/ai"
)

const (
	// observabilityFlushTimeout bounds the final trace/metric flush, which
	// runs last, after the drain.
	observabilityFlushTimeout = 5 * time.Second

	// projectOrganizationCacheTTL bounds the Project -> Organization cache; the
	// mapping never changes after creation, so the TTL only bounds memory.
	projectOrganizationCacheTTL = 10 * time.Minute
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
	var err error
	if len(os.Args) > 1 && os.Args[1] == rotateSecretKeyCommand {
		err = runRotateSecretKey(ctx, os.Stdout)
	} else if len(os.Args) > 1 && os.Args[1] == migrateCommand {
		err = runMigrate(ctx)
	} else {
		err = run(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("ai-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	// Loaded before anything is started: a bad key spec must stop the process,
	// not surface on the first credential write.
	keys, err := secretbox.LoadKeyring(ctx, secretref.NewResolver(), cfg.SecretEncryptionKeys)
	if err != nil {
		return fmt.Errorf("load secret encryption keys: %w", err)
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "ai-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// `ai-admin migrate` applies the schema (ADR-0143); the serving process never
	// does, so its database user needs no DDL privilege.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "ai-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	orgPlatform, err := svcauth.DialClient(ctx, cfg.OrganizationPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		organizationv1.NewOrganizationPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial organization platform admin %s: %w", cfg.OrganizationPlatformAdminAddr, err)
	}
	projectPlatform, err := svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		projectv1.NewProjectPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial project platform admin %s: %w", cfg.ProjectPlatformAdminAddr, err)
	}

	if cfg.AllowInsecureEndpoints {
		logger.WarnContext(ctx, "ai-admin: AI_ADMIN_ALLOW_INSECURE_ENDPOINTS is on; http and internal base_urls are accepted (development only)")
	}
	credentials := airepo.NewCredentialRepository(pool)
	core := ai.NewCredentialCore(credentials, keys, ai.EndpointPolicy{AllowInsecure: cfg.AllowInsecureEndpoints}, llmVerifier{allowInsecure: cfg.AllowInsecureEndpoints})

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return fmt.Errorf("connect audit: %w", err)
	}
	auditlog.AnnounceRecording(ctx, logger, "ai-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "AI_ADMIN_AUDIT_WRITER_ADDR", "no AI credential events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "ai-admin", shutdownAudit)
	auditor := ai.NewCredentialAuditor(auditRecorder, cfg.InternalProjectID)

	tenantOpts := []ai.ConnectServerOption{
		ai.WithAuditor(auditor),
		ai.WithUsageReader(airepo.NewUsageRepository(pool), nil),
		ai.WithProjectOrganizations(ai.NewCachedProjectOrganizations(
			ai.NewProjectPlatformOrganizations(projectPlatform), projectOrganizationCacheTTL)),
	}
	if cfg.GatewayURL != "" {
		runRepo := airepo.NewRunRepository(pool)
		// DisableCache: ai's ACL user may only GET and SET. ForceSingleClient: the
		// cluster probe is a command that user may not run.
		valkeyClient, err := observability.NewValkeyClient(valkey.ClientOption{
			InitAddress: []string{cfg.ValkeyAddr}, Username: cfg.ValkeyUsername, Password: cfg.ValkeyPassword,
			DisableCache: true, ForceSingleClient: true,
		})
		if err != nil {
			return fmt.Errorf("connect valkey: %w", err)
		}
		defer valkeyClient.Close()
		agentDeps := ai.AnalyzerDeps{
			LLM:       llmFactory{allowInsecure: cfg.AllowInsecureEndpoints},
			Connector: toolConnector{host: cfg.GatewayURL},
			Runs:      ai.NewRunRecorder(runRepo, auditRecorder, nil),
			Usage:     airepo.NewUsageRepository(pool),
		}
		designDeps := ai.DesignerDeps{
			LLM: agentDeps.LLM, Connector: agentDeps.Connector, Runs: agentDeps.Runs, Usage: agentDeps.Usage,
			Validator: ai.NewManifestChecker(gatewayBackends{host: cfg.GatewayURL}),
		}
		tenantOpts = append(tenantOpts,
			ai.WithAnalyzer(ai.NewAnalyzer(agentDeps)),
			ai.WithChatter(ai.NewChatter(agentDeps)),
			ai.WithDesigner(ai.NewDesigner(designDeps)),
			ai.WithRuns(ai.NewValkeyResultStore(valkeyClient), runRepo))
	} else {
		logger.WarnContext(ctx, "ai-admin: AI_ADMIN_GATEWAY_URL is not set; AnalyzeFailure, Chat and DesignArchitecture are disabled")
	}
	tenantServer := ai.NewConnectServer(core, authzClient, organizationRoles{client: orgPlatform}, logger, tenantOpts...)
	operatorServer := ai.NewOperatorConnectServer(core, logger, ai.WithOperatorAuditor(auditor))

	// The Operator service and the internal listener trust ForwardAuth's status headers, so
	// a pod that reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "AI_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	serviceInterceptor, err := observability.NewConnectOtelInterceptor("ai-admin")
	if err != nil {
		return err
	}
	tenantRPC := connect.NewServer(serviceInterceptor)
	aiv1connect.RegisterAiServiceHandler(tenantRPC, tenantServer)
	operatorRPC := connect.NewServer(serviceInterceptor, reverify)
	aiv1connect.RegisterAiOperatorServiceHandler(operatorRPC, operatorServer)
	httpServer := httpserve.NewServer(newHTTPMux(tenantRPC, operatorRPC))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	internalInterceptor, err := observability.NewConnectOtelInterceptor("ai-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	svcOperatorServer := connect.NewServer(internalInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(svcOperatorServer, ai.NewServiceOperatorServer(projectPurger{store: credentials}))
	internalHTTPServer := httpserve.NewServer(newInternalMux(svcOperatorServer))
	internalListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "ai-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "ai-admin: HTTP listening", "addr", cfg.HTTPAddr)

	serveErr := httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: internalHTTPServer, Listener: internalListener},
	)
	// Runs outlive their requests: give them the same grace, then record the
	// rest as failed while the database is still open.
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancelDrain()
	tenantServer.Shutdown(drainCtx)
	return serveErr
}

// newHTTPMux serves the credential APIs plus a /metrics scrape endpoint. It
// never routes ServiceOperatorService.
func newHTTPMux(servers ...*connect.Server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/metrics", observability.MetricsHandler())
	for _, server := range servers {
		connecthttp.Mount(mux, server)
	}
	return mux
}

// newInternalMux serves ServiceOperatorService and nothing else: no /metrics
// and no credential APIs. It is guarded by platform status claims alone, so it
// must stay off the public listener.
func newInternalMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
