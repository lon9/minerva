// Command metering-admin is Metering Service's process entrypoint (docs/design/metering-service-design.md).
// It serves MeteringService, the tenant API that reads a Project's usage from its own Postgres,
// and ServiceOperatorService plus the Operator-only MeteringPlatformAdminService on a second
// internal-only listener. In the background, the replica
// that holds the leader lock collects usage from every UsageSourceService once per tick,
// rolls the settled days up and keeps the monthly partitions.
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
	"sync"
	"syscall"
	"time"

	"connectrpc.com/connect/v2"

	"connectrpc.com/otelconnect"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"

	meteringdb "github.com/lon9/minerva/db/metering"
	"github.com/lon9/minerva/db/meteringrepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	organizationv1 "github.com/lon9/minerva/proto/paas/organization/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/metering"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs last, after the
// drain.
const observabilityFlushTimeout = 5 * time.Second

// poolReservedConnsForLeader accounts for the one connection the leader lock holds for as long as
// this replica leads, on top of the DatabaseMaxConns the queries share.
const poolReservedConnsForLeader = 1

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// Restore default signal handling after the first signal so a second Ctrl-C during a slow
	// drain kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := execute(ctx, logger, os.Args[1:], os.Getenv)
	stop()
	if err != nil {
		logger.Error("metering-admin: fatal", "error", err)
		os.Exit(1)
	}
}

// errUsage is returned for any argument list execute does not recognise.
var errUsage = errors.New("usage: metering-admin [migrate]")

// execute dispatches on the command line: no arguments serves, `migrate` runs the schema
// migration Job (deploy/helm/metering-admin) and exits. Anything else is refused, so no flag can
// widen what the binary does.
func execute(ctx context.Context, logger *slog.Logger, args []string, getenv func(string) string) error {
	switch {
	case len(args) == 0:
		return run(ctx, logger, getenv)
	case len(args) == 1 && args[0] == "migrate":
		return runMigrate(ctx, logger, getenv)
	default:
		return errUsage
	}
}

// runMigrate applies db/metering's migrations and nothing else, so the Job needs only the
// database URL. The serving process does not migrate (ADR-0143); the Job makes a bad
// migration fail the release before any new replica starts.
func runMigrate(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	dsn := getenv("METERING_ADMIN_DATABASE_URL")
	if dsn == "" {
		return errors.New("metering-admin migrate: missing required env var: METERING_ADMIN_DATABASE_URL")
	}
	if err := dbconfig.MigrateWithContext(ctx, dsn, meteringdb.Migrate); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	logger.Info("metering-admin migrate: schema up to date")
	return nil
}

func run(ctx context.Context, logger *slog.Logger, getenv func(string) string) error {
	cfg, err := loadConfig(getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "metering-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	// `metering-admin migrate` applies the schema (ADR-0143); the serving process never does.
	// Partition maintenance still needs DDL rights, but only for creating partitions.
	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns+poolReservedConnsForLeader, "metering-admin")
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

	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	auditRecorder, shutdownAudit, err := newAuditRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	auditlog.AnnounceRecording(ctx, logger, "metering-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "METERING_ADMIN_AUDIT_WRITER_ADDR", "no usage export is recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "metering-admin", shutdownAudit)

	// The gauges bind to the process MeterProvider observability.Start installed.
	if err := metering.RegisterCollectionGauges(otel.Meter(metering.OTelMeterName), meteringrepo.NewCollectorRunRepository(pool), time.Now); err != nil {
		return err
	}

	hourly := meteringrepo.NewHourlyRepository(pool)
	daily := meteringrepo.NewDailyRepository(pool)
	runner, err := newRunner(ctx, logger, cfg, pool, hourly, daily)
	if err != nil {
		return err
	}
	leaderCtx, stopLeader := context.WithCancel(ctx)
	var leaderDone sync.WaitGroup
	leaderDone.Go(func() {
		metering.RunLeader(leaderCtx, leaderLocker{meteringrepo.NewLeaderLocker(pool)}, cfg.TickInterval, runner.Tick,
			func(err error) {
				logger.ErrorContext(leaderCtx, "metering-admin: collection tick failed", "error", err)
			})
	})
	// The leader loop is joined before pool.Close runs (deferred above), so it releases the
	// connection that holds the leader lock instead of racing shutdown.
	defer leaderDone.Wait()
	defer stopLeader()

	serverOpts := []metering.ServerOption{metering.WithAuditRecorder(auditRecorder)}
	if cfg.OrganizationPlatformAdminAddr != "" {
		orgPlatform, err := svcauth.DialClient(ctx, cfg.OrganizationPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			organizationv1.NewOrganizationPlatformAdminServiceClient)
		if err != nil {
			return fmt.Errorf("dial organization platform admin %s: %w", cfg.OrganizationPlatformAdminAddr, err)
		}
		serverOpts = append(serverOpts, metering.WithOrganizationRoles(organizationRoles{client: orgPlatform}))
	} else {
		logger.InfoContext(ctx, "metering-admin: GetOrganizationProjectUsage is off (METERING_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR is unset)")
	}
	server := metering.NewServer(metering.NewUsageService(hourly, daily), authzClient, serverOpts...)
	serviceInterceptor, err := observability.NewConnectOtelInterceptor("metering-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor)
	meteringv1connect.RegisterMeteringServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason documented in
	// cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("metering-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listeners' guards trust ForwardAuth's status headers, so a pod that
	// reaches them directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "METERING_ADMIN", os.Getenv)
	if err != nil {
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, metering.NewServiceOperatorServer())
	platformAdminServer := connect.NewServer(operatorInterceptor, reverify, metering.BindingInterceptor())
	meteringv1connect.RegisterMeteringPlatformAdminServiceHandler(platformAdminServer, metering.NewPlatformAdminServer(daily, hourly, meteringrepo.NewCollectorRunRepository(pool),
		metering.WithPlatformAuditRecorder(auditRecorder)))
	operatorHTTPServer := httpserve.NewServer(newServiceOperatorMux(operatorServer, platformAdminServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "metering-admin: ServiceOperatorService HTTP listening (ADR-0029: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "metering-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newRunner wires one collector or sampler for every source that has an address, the daily
// rollup and the partition maintenance. A source without an address is logged and skipped, so
// a local run without every service up still collects what it can.
func newRunner(ctx context.Context, logger *slog.Logger, cfg config, pool *pgxpool.Pool, hourly *meteringrepo.HourlyRepository, daily *meteringrepo.DailyRepository) (*metering.Runner, error) {
	runs := meteringrepo.NewCollectorRunRepository(pool)
	samples := meteringrepo.NewSampleRepository(pool)
	projectPlatform, err := svcauth.DialClient(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		projectv1.NewProjectPlatformAdminServiceClient)
	if err != nil {
		return nil, fmt.Errorf("dial project platform admin: %w", err)
	}
	orgs := metering.NewProjectOrganizationResolver(projectPlatform)
	warner := metering.NewRetentionWarner(0, logger)

	runner := metering.NewRunner(metering.RunnerConfig{Horizon: cfg.Horizon})
	for _, def := range metering.Sources() {
		addr, ok := cfg.SourceAddrs[def.Name]
		if !ok {
			logger.WarnContext(ctx, "metering-admin: usage source not collected ("+sourceAddrEnv(def.Name)+" is unset)", "source", def.Name)
			continue
		}
		rpc, err := svcauth.DialClient(ctx, addr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
			meteringv1.NewUsageSourceServiceClient)
		if err != nil {
			return nil, fmt.Errorf("dial usage source %s: %w", def.Name, err)
		}
		source := metering.NewSourceClient(rpc)
		// A source that does not (yet) declare its meters is not fatal: every call to it is
		// then recorded as failed, which is visible, and it recovers once the source is fixed.
		if err := metering.VerifySource(ctx, def.Name, source); err != nil {
			logger.ErrorContext(ctx, "metering-admin: usage source does not declare its catalog meters", "source", def.Name, "error", err)
		}
		if collectorCfg, ok := metering.CollectorConfigFor(def.Name, cfg.LateWindow); ok {
			collectorCfg.Retention = warner
			runner.AddCollector(metering.NewCollector(collectorCfg, source, hourly, runs, orgs))
		}
		if samplerCfg, ok := metering.SamplerConfigFor(def.Name, cfg.LateWindow); ok {
			runner.AddSampler(metering.NewSampler(samplerCfg, source, samples, hourly, runs, orgs))
		}
	}
	runner.SetRollup(metering.NewRollup(metering.RollupConfig{LateWindow: cfg.LateWindow}, daily, runs))
	runner.SetPartitions(metering.NewPartitions(metering.PartitionConfig{}, hourly))
	return runner, nil
}

// leaderLocker adapts meteringrepo.LeaderLocker to metering.LeaderLocker. It exists because the
// repository returns its concrete *Lease: returning that as a metering.Lease directly would turn
// "not the leader" (a nil *Lease) into a non-nil interface.
type leaderLocker struct{ inner *meteringrepo.LeaderLocker }

func (l leaderLocker) TryAcquire(ctx context.Context) (metering.Lease, bool, error) {
	lease, ok, err := l.inner.TryAcquire(ctx)
	if err != nil || !ok {
		return nil, false, err
	}
	return lease, true, nil
}

// newHTTPMux serves the tenant MeteringService plus a /metrics scrape endpoint. It never routes
// ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newServiceOperatorMux serves ServiceOperatorService and the Operator-only
// MeteringPlatformAdminService and nothing else: no /metrics and no tenant MeteringService. Both
// are guarded by platform status claims alone (trusted_system_service / is_operator), so they
// must stay off the public listener.
func newServiceOperatorMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
