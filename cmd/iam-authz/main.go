// Command iam-authz is IAM Authz's process entrypoint (design doc 2, 6):
// the high-frequency, read-only authorization-check service, exposing
// IamAuthzService over gRPC and the ForwardAuth JWT-verification endpoint
// over HTTP, deployed independently from IAM Admin.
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

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/valkey-io/valkey-go"
	"github.com/valkey-io/valkey-go/valkeycompat"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/db/cache"
	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/dbconfig"
	"github.com/lon9/minerva/pkg/grpcserve"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/authz"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
	"github.com/lon9/minerva/services/iam/authz/ratelimit"
)

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// A second signal during a slow drain kills the process.
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("iam-authz: fatal", "error", err)
		os.Exit(1)
	}
}

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// on a context detached from the (already cancelled) signal context.
const observabilityFlushTimeout = 5 * time.Second

// shutdownTimeout bounds how long SIGTERM waits for in-flight checks. Each one is
// a few cache or database reads, and every API request waits on one.
const shutdownTimeout = 10 * time.Second

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "iam-authz",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	poolCfg, err := dbconfig.NewPoolConfig(cfg.DatabaseURL, cfg.DatabaseMaxConns, "iam-authz")
	if err != nil {
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	valkeyRawClient, err := observability.NewValkeyClient(valkey.ClientOption{
		InitAddress:       []string{cfg.ValkeyAddr},
		Username:          cfg.ValkeyUsername,
		Password:          cfg.ValkeyPassword,
		PipelineMultiplex: cfg.ValkeyPipelineMultiplex,
	})
	if err != nil {
		return fmt.Errorf("connect valkey: %w", err)
	}
	defer valkeyRawClient.Close()
	valkeyClient := valkeycompat.NewAdapter(valkeyRawClient)

	svc := authz.NewService(
		repo.NewRoleBindingRepository(pool),
		repo.NewGroupRepository(pool),
		repo.NewRoleRepository(pool),
		repo.NewPermissionRepository(pool),
		authz.WithEffectivePermissionsCache(cache.NewEffectivePermissionsCache(valkeyClient)),
		authz.WithProjectStates(repo.NewProjectStateRepository(pool)),
		authz.WithDeactivatedUsers(repo.NewUserRepository(pool)),
		authz.WithRevokedMCPClients(repo.NewMCPClientRepository(pool)),
		authz.WithServiceEnablements(repo.NewProjectServiceEnablementRepository(pool), repo.NewTrustedSystemServiceRepository(pool)),
	)

	verifier, err := forwardauth.NewJWKSVerifier(ctx, cfg.JWKSURL, cfg.JWTIssuer, cfg.JWTAudience)
	if err != nil {
		return fmt.Errorf("build JWT verifier: %w", err)
	}
	// ForwardAuth limits MCP clients' tokens to their scope (ADR-0034), so it
	// accepts them.
	verifier = verifier.AcceptingMCP()

	limiter := ratelimit.New(valkeyRawClient,
		ratelimit.Limit{Window: time.Minute, Max: cfg.MCPRateLimitPerMinute},
		ratelimit.Limit{Window: time.Hour, Max: cfg.MCPRateLimitPerHour},
		ratelimit.Limit{Window: time.Minute, Max: cfg.MCPUserRateLimitPerMinute, PerUser: true},
		ratelimit.Limit{Window: time.Hour, Max: cfg.MCPUserRateLimitPerHour, PerUser: true})

	grpcListener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen grpc %s: %w", cfg.GRPCAddr, err)
	}
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	httpListener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		_ = grpcListener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "iam-authz: gRPC listening", "addr", cfg.GRPCAddr)
	logger.InfoContext(ctx, "iam-authz: HTTP listening", "addr", cfg.HTTPAddr)
	handler := newHTTPHandler(&forwardauth.Handler{Verifier: verifier, MCPLimiter: limiter, Revocations: svc}, cfg.PprofEnabled)
	return serve(ctx, newGRPCServer(authz.NewGRPCServer(svc)), grpcListener, httpserve.NewServer(handler), httpListener)
}

// serve runs both servers until ctx is cancelled or one of them ends, then drains
// them: a listener that failed must not leave the process half alive.
func serve(ctx context.Context, grpcServer *grpc.Server, grpcListener net.Listener, httpServer *http.Server, httpListener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	grpcErr := make(chan error, 1)
	go func() {
		err := grpcserve.Serve(ctx, grpcServer, grpcListener, shutdownTimeout)
		cancel()
		grpcErr <- err
	}()
	httpErr := httpserve.Serve(ctx, httpServer, httpListener, shutdownTimeout)
	cancel()
	return errors.Join(httpErr, <-grpcErr)
}

// newGRPCServer wires an IamAuthzServiceServer into a grpc.Server carrying
// an OTel server StatsHandler (design doc 4章), split out so
// tests can drive it against a real listener without depending on
// *authz.Service's Postgres/Valkey dependencies.
func newGRPCServer(svc iamv1.IamAuthzServiceServer) *grpc.Server {
	s := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	iamv1.RegisterIamAuthzServiceServer(s, svc)
	return s
}

// newHTTPHandler builds the process's HTTP handler (design doc 4/15章
// Phase 3): the ForwardAuth endpoint wrapped in otelhttp so its spans land
// on the process-global TracerProvider, plus a /metrics scrape endpoint
// left unwrapped (a Prometheus scrape isn't itself worth tracing). Split
// out so tests can drive it directly via httptest without a
// real listener.
func newHTTPHandler(forwardAuth *forwardauth.Handler, pprofEnabled bool) http.Handler {
	mux := http.NewServeMux()
	// Path fixed by deploy/helm/traefik/dynamic/middlewares.yml's forwardAuth.address.
	mux.Handle("/forwardauth", otelhttp.NewHandler(forwardAuth, "forwardauth"))
	mux.Handle("/metrics", observability.MetricsHandler())
	observability.MountPprof(mux, pprofEnabled)
	return mux
}
