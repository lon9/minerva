// Command workload-auth is the ForwardAuth target for IAM-mode Functions and
// Applications (ADR-0111, ADR-0122). Traefik calls it before the activator, so
// an unauthenticated request never wakes a scale-to-zero Function.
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

	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/tokenverify"
	"github.com/lon9/minerva/services/workloadauth"
)

const observabilityFlushTimeout = 5 * time.Second

// jwksFetchTimeout bounds one JWKS request through a private CA.
const jwksFetchTimeout = 10 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ctx.Done()
		stop()
	}()
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("workload-auth: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "workload-auth",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	trust, err := platformtls.Load(cfg.PlatformCAFile)
	if err != nil {
		return err
	}
	var jwksOpts []tokenverify.JWKSOption
	if trust != nil {
		jwksOpts = append(jwksOpts, tokenverify.WithHTTPClient(trust.HTTPClient(jwksFetchTimeout)))
	}
	verifier, err := tokenverify.NewJWKSVerifier(ctx, cfg.JWKSURL, cfg.JWTIssuer, cfg.JWTAudience, jwksOpts...)
	if err != nil {
		return fmt.Errorf("build access token verifier: %w", err)
	}
	// InvokeFunction forwards an MCP client's token here; the handler limits it.
	verifier = verifier.AcceptingMCP()
	authzClient, err := authz.Dial(cfg.AuthzNodeAgentSocketPath, cfg.AuthzFallbackAddr)
	if err != nil {
		return fmt.Errorf("dial iam authz: %w", err)
	}
	defer authzClient.Close()

	handler := workloadauth.NewHandler(verifier, authzClient, logger)
	mux := observability.NewServiceMux(workloadauth.FunctionPathPrefix, handler)
	mux.Handle(workloadauth.ApplicationPathPrefix, handler)
	srv := httpserve.NewServer(mux)
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}
	logger.InfoContext(ctx, "workload-auth: HTTP listening", "addr", cfg.HTTPAddr)
	return httpserve.Serve(ctx, srv, listener, cfg.ShutdownTimeout)
}
