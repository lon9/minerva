// Command audit-admin is the Audit Log Service's query process
// (audit-log-design.md 2章): it serves AuditService (list/get events,
// retention policy) as a Connect handler, backed by ClickHouse (events) and
// Postgres (metadata). It is split from audit-writer (ingest) so query load
// and ingest load scale independently.
//
// It wires configuration, observability, both data stores, the IAM authz client
// and graceful shutdown, and serves the guarded AuditService query and
// retention-policy RPCs (services/audit.QueryServer, Phase 4).
//
// AuditPlatformAdminService (Operator-only, 3.4節) is served by
// services/audit.PlatformServer on a second listener that must stay off the
// public Traefik entrypoint. It is guarded by the is_operator claim alone and
// reads only the internal Project's events.
package main

import (
	"context"
	"errors"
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
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lon9/minerva/db/auditch"
	"github.com/lon9/minerva/db/auditchrepo"
	"github.com/lon9/minerva/db/auditrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/proto/paas/audit/v1/auditv1connect"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/audit"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// after the drain, so the whole shutdown stays within
// ShutdownTimeout + observabilityFlushTimeout.
const observabilityFlushTimeout = 5 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := execute(ctx, logger, os.Args[1:])
	stop()
	if err != nil {
		logger.Error("audit-admin: fatal", "error", err)
		os.Exit(1)
	}
}

// errUsage is returned for any argument list execute does not recognise.
var errUsage = errors.New("usage: audit-admin [migrate|archive|prune]")

// execute dispatches on the command line: no arguments serves, `migrate` runs
// the schema-migration Job (audit-log-design.md 7章), `archive` runs the
// archive export Job (4.5節) and `prune` the expired-partition Job (4.3節).
// Anything else is refused, so no flag can widen what the binary does.
func execute(ctx context.Context, logger *slog.Logger, args []string) error {
	switch {
	case len(args) == 0:
		return run(ctx, logger)
	case len(args) == 1 && args[0] == "migrate":
		cfg, err := loadMigrateConfig()
		if err != nil {
			return err
		}
		return runMigrate(ctx, logger, cfg)
	case len(args) == 1 && args[0] == "archive":
		cfg, err := loadArchiveConfig()
		if err != nil {
			return err
		}
		return runArchive(ctx, logger, cfg)
	case len(args) == 1 && args[0] == "prune":
		cfg, err := loadPruneConfig()
		if err != nil {
			return err
		}
		return runPrune(ctx, logger, cfg)
	default:
		return errUsage
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "audit-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// Postgres holds the metadata (retention policies, archive runs). Neither
	// its schema nor ClickHouse's is applied here: `audit-admin migrate` does
	// both, so the runtime user needs no DDL privilege (audit-log-design.md 7章).
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "audit-admin")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	chConn, err := auditch.Open(ctx, cfg.ClickHouseDSN, nil)
	if err != nil {
		return fmt.Errorf("connect clickhouse: %w", err)
	}
	defer func() { _ = chConn.Close() }()

	// Dialed against the local Node Agent's UDS first, falling back to IAM
	// Authz directly if that socket is unreachable (ADR-0012), the same path
	// cmd/iam-admin and cmd/project-admin use.
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()
	logger.InfoContext(ctx, "audit-admin: postgres, clickhouse and iam authz ready")

	// The tenant-facing query API: every RPC authorizes the caller against the
	// target project through IAM before it reads ClickHouse or Postgres.
	buckets, err := newBucketVerifier(ctx, logger, cfg.Archive)
	if err != nil {
		return err
	}
	archiveKeys, err := loadArchiveKeys(cfg.ArchivePublicKeysFile)
	if err != nil {
		return err
	}
	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	defer auditlog.ShutdownOnExit(ctx, logger, "audit-admin", shutdownAudit)
	queryServer, err := audit.NewQueryServer(audit.QueryDeps{
		Events:      auditchrepo.NewEventRepository(chConn),
		Policies:    auditrepo.NewRetentionPolicyRepository(pool),
		Authz:       authzClient,
		Buckets:     buckets,
		ArchiveKeys: archiveKeys,
		Audit:       auditRecorder,
		Logger:      logger,
	})
	if err != nil {
		return err
	}
	mux, err := newHTTPMux(queryServer)
	if err != nil {
		return err
	}
	// The Operator-only platform-scope query API. No IAM call: the guard is the
	// is_operator claim ForwardAuth forwards (ADR-0049).
	platformServer, err := audit.NewPlatformServer(audit.PlatformDeps{
		Events:            auditchrepo.NewEventRepository(chConn),
		InternalProjectID: cfg.InternalProjectID,
		ArchivePolicies:   auditrepo.NewRetentionPolicyRepository(pool),
		Logger:            logger,
	})
	if err != nil {
		return err
	}
	// The internal listener's guards trust ForwardAuth's status headers, so a pod that
	// reaches it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "AUDIT_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	platformMux, err := newPlatformHTTPMux(platformServer, audit.NewServiceOperatorServer(auditrepo.NewRetentionPolicyRepository(pool), auditrepo.NewArchiveLocker(pool)), caller.ReverifyInterceptor(statusVerifier))
	if err != nil {
		return err
	}
	// httpserve.NewServer serves HTTP/1.1 and unencrypted HTTP/2, so a real gRPC
	// client can reach the Connect handler.
	httpServer := httpserve.NewServer(mux)
	// "tcp4" for the same WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "audit-admin: HTTP listening", "addr", cfg.HTTPAddr)

	// AuditPlatformAdminService gets its own listener, never the one behind the
	// public Traefik entrypoint (audit-log-design.md 3.4節; same shape as
	// cmd/iam-admin's PlatformHTTPAddr). Both protocols, as on the main listener.
	platformHTTPServer := httpserve.NewServer(platformMux)
	platformListener, err := net.Listen("tcp4", cfg.PlatformHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.PlatformHTTPAddr, err)
	}
	logger.InfoContext(ctx, "audit-admin: AuditPlatformAdminService HTTP listening (audit-log-design.md 3.4節: must stay off the public Traefik entrypoint)", "addr", cfg.PlatformHTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: platformHTTPServer, Listener: platformListener},
	)
}

// newHTTPMux builds the mux the HTTP server serves: AuditService's Connect
// handler (instrumented via otelconnect) and the /metrics scrape endpoint.
// AuditIngestService is deliberately absent: ingest belongs to audit-writer.
func newHTTPMux(auditService auditv1connect.AuditServiceHandler) (*http.ServeMux, error) {
	interceptorOpt, err := observability.NewConnectOtelInterceptor("audit-admin")
	if err != nil {
		return nil, err
	}
	server := connect.NewServer(interceptorOpt)
	auditv1connect.RegisterAuditServiceHandler(server, auditService)
	return observability.NewConnectServiceMux(server), nil
}

// newPlatformHTTPMux builds the mux of the internal-only listener: the
// AuditPlatformAdminService and ServiceOperatorService (ADR-0029, IAM's
// InitializeServiceCatalog pulls the permission catalog through it) Connect
// handlers and nothing else. Both are guarded by platform status claims alone
// (is_operator, or trusted_system_service for the catalog) and must stay off the
// public listener. The tenant API, ingest and /metrics are deliberately absent.
// WithTrustRemote links traces to the caller's, as the other internal-only
// listeners (cmd/iam-admin, cmd/project-admin) do.
func newPlatformHTTPMux(platformService auditv1connect.AuditPlatformAdminServiceHandler, serviceOperator serviceoperatorv1connect.ServiceOperatorServiceHandler, reverify connect.ServerInterceptor) (*http.ServeMux, error) {
	interceptorOpt, err := observability.NewConnectOtelInterceptor("audit-admin", otelconnect.WithTrustRemote())
	if err != nil {
		return nil, err
	}
	platformRPC := connect.NewServer(interceptorOpt, reverify, audit.BindingInterceptor())
	auditv1connect.RegisterAuditPlatformAdminServiceHandler(platformRPC, platformService)
	serviceOperatorRPC := connect.NewServer(interceptorOpt, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(serviceOperatorRPC, serviceOperator)
	return observability.NewConnectInternalMux(platformRPC, serviceOperatorRPC), nil
}

// newBucketVerifier builds the Storage-backed archive bucket check, or returns
// nil when it is not configured (turning archive on is then refused). It must
// return a nil interface, not a typed nil, because QueryServer tests Buckets
// against nil.
func newBucketVerifier(ctx context.Context, logger *slog.Logger, cfg archiveConfig) (audit.BucketVerifier, error) {
	if !cfg.Enabled() {
		logger.InfoContext(ctx, "audit-admin: archive bucket verification is off (AUDIT_ADMIN_STORAGE_ADDR is unset); enabling archive is refused")
		return nil, nil
	}
	granter, err := svcauth.DialClient(ctx, cfg.IAMPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		iamv1.NewIamPlatformAdminServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial iam platform admin: %w", err)
	}
	storage, err := svcauth.DialClient(ctx, cfg.StorageAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		storagev1.NewStorageServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial storage: %w", err)
	}
	logger.InfoContext(ctx, "audit-admin: archive bucket verification is on", "storage", cfg.StorageAddr)
	return audit.NewStorageBucketVerifier(granter, storage), nil
}
