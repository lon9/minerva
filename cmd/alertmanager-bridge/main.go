// Command alertmanager-bridge receives Alertmanager's webhook and turns each
// alert into an Operator-scope notification through
// NotificationPlatformAdminService.SendNotification, authenticated as a
// platform-automation service account (OPS-04, ADR-0135 Decision 10, ADR-0125).
//
// It is not exposed through Traefik: the listener is reachable only from the
// Alertmanager pod (NetworkPolicy) and demands a bearer token on top.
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

	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/svcauth"
	notificationv1 "github.com/lon9/minerva/proto/paas/notification/v1"
	"github.com/lon9/minerva/services/alertbridge"
)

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
		logger.Error("alertmanager-bridge: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	client, err := svcauth.DialClient(ctx, cfg.NotificationPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		notificationv1.NewNotificationPlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial notification platform admin: %w", err)
	}
	handler, err := alertbridge.NewHandler(client, cfg.Token)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.Handle("/alerts", handler)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	logger.InfoContext(ctx, "alertmanager-bridge: listening", "addr", listener.Addr().String())
	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpserve.NewServer(mux), Listener: listener},
	)
}
