// Command iam-nodeagent is the IAM Authz Node Agent's process entrypoint
// (design doc 6.2-6.4): an L1-cache-fronted proxy for IamAuthzService,
// exposed over a Unix Domain Socket. Production runs one per node as a
// DaemonSet (deploy/helm/iam-nodeagent); in local dev, goreman (Procfile)
// runs a single instance the same way, so pkg/authz.Dial's callers exercise
// the identical UDS-primary/gRPC-fallback path in both environments.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/grpckeepalive"
	"github.com/lon9/minerva/pkg/observability"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/nodeagent"
)

func main() {
	logger := observability.NewLogger(os.Stdout)
	if err := run(context.Background(), logger); err != nil {
		logger.Error("iam-nodeagent: fatal", "error", err)
		os.Exit(1)
	}
}

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// on a context detached from the (already cancelled) signal context.
const observabilityFlushTimeout = 5 * time.Second

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "iam-nodeagent",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	s, lis, closeBackend, err := buildServer(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = closeBackend() }()

	// "tcp4" (not "tcp" + net.Listen's default wildcard-favors-IPv6
	// dual-stack socket) for the same WSL2/Docker Desktop localhost-
	// forwarding reason as cmd/iam-admin/main.go: a dual-stack socket shows
	// up solely under /proc/net/tcp6, which WSL2 doesn't relay to Windows,
	// so Docker Desktop's host.docker.internal (an IPv4 address, used by
	// the local dev Prometheus's scrape config) can't reach it.
	metricsListener, err := net.Listen("tcp4", cfg.MetricsAddr)
	if err != nil {
		return fmt.Errorf("iam-nodeagent: listen metrics %s: %w", cfg.MetricsAddr, err)
	}
	metricsServer := &http.Server{Handler: newMetricsMux()}
	go func() {
		logger.InfoContext(ctx, "iam-nodeagent: /metrics listening", "addr", cfg.MetricsAddr)
		if err := metricsServer.Serve(metricsListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.ErrorContext(ctx, "iam-nodeagent: metrics server error", "error", err)
		}
	}()
	defer metricsServer.Close()

	logger.InfoContext(ctx, "iam-nodeagent: gRPC listening", "socket", cfg.SocketPath, "backend", cfg.BackendAddr)
	return s.Serve(lis)
}

// newMetricsMux builds the standalone /metrics mux run() starts on its own
// listener (cfg.MetricsAddr, design doc 15章 Phase 3): iam-nodeagent's only
// other listener serves gRPC over a Unix Domain Socket, which can't also
// carry a Prometheus scrape over plain HTTP. pprof is never mounted here,
// unlike cmd/audit-writer's and cmd/notification-worker's newMetricsMux.
func newMetricsMux() *http.ServeMux {
	return observability.NewMetricsMux(false)
}

// buildServer wires cfg into a ready-to-serve gRPC server and its Unix
// Domain Socket listener, plus a func to close the backend connection. It
// is split out from run so tests can drive the real wiring (real backend
// dial, real UDS listener) without blocking on Serve.
func buildServer(cfg config) (server *grpc.Server, lis net.Listener, closeBackend func() error, err error) {
	creds, err := backendCredentials(cfg.BackendTLS)
	if err != nil {
		return nil, nil, nil, err
	}
	backendConn, err := grpc.NewClient(cfg.BackendAddr,
		grpc.WithTransportCredentials(creds),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpckeepalive.DialOption(),
	)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("iam-nodeagent: dial backend %s: %w", cfg.BackendAddr, err)
	}
	backend := iamv1.NewIamAuthzServiceClient(backendConn)

	lis, err = newSocketListener(cfg.SocketPath)
	if err != nil {
		backendConn.Close()
		return nil, nil, nil, err
	}

	cache := nodeagent.NewCache(cfg.CacheSize, cfg.CacheTTL)
	srv := nodeagent.NewServer(backend, cache)

	s := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	iamv1.RegisterIamAuthzServiceServer(s, srv)

	return s, lis, backendConn.Close, nil
}
