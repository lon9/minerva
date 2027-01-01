// Command function-trigger-dispatcher delivers PubSub messages to Functions
// (ADR-0110). Per workload cluster it watches the Functions' spec.triggers[],
// and for each trigger pulls the Subscription with a short-lived SUBSCRIBER
// credential and calls the Function over its in-cluster address as CloudEvents.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"

	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/svcauth"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/services/function/trigger"
)

const observabilityFlushTimeout = 5 * time.Second

func main() {
	logger := observability.NewLogger(os.Stdout)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, logger)
	stop()
	if err != nil {
		logger.Error("function-trigger-dispatcher: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "function-trigger-dispatcher",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	metricsServer := newMetricsServer(cfg.MetricsAddr)
	go func() {
		logger.InfoContext(ctx, "function-trigger-dispatcher: metrics listening", "addr", cfg.MetricsAddr)
		if err := metricsServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.ErrorContext(ctx, "function-trigger-dispatcher: metrics server error", "error", err)
		}
	}()
	defer func() { _ = metricsServer.Close() }()

	kube, err := kubeclient.New()
	if err != nil {
		return err
	}
	pubsubClient, err := dialPubSub(ctx, cfg)
	if err != nil {
		return err
	}
	reporter := trigger.NewStatusWriter(kube, time.Now)
	httpClient := trigger.NewClient()
	if cfg.CallAddr != "" {
		httpClient = trigger.NewClientVia(cfg.CallAddr)
		logger.WarnContext(ctx, "function-trigger-dispatcher: calling Functions through FUNCTION_TRIGGER_DISPATCHER_CALL_ADDR (outside the cluster; development only)", "addr", cfg.CallAddr)
	}
	connector := &trigger.Connector{
		PubSub:        trigger.NewPubSubAPI(pubsubClient),
		Dial:          natsDialer(cfg.NATSTLSFirst),
		HTTPClient:    httpClient,
		FunctionURL:   trigger.FunctionURL,
		CredentialTTL: cfg.CredentialTTL,
		RenewBefore:   cfg.RenewBefore,
		FetchWait:     cfg.FetchWait,
		NakDelay:      cfg.NakDelay,
		CallTimeout:   cfg.CallTimeout,
		Metrics:       trigger.NewOTelMetrics(otel.Meter(trigger.OTelMeterName)),
		Reporter:      reporter,
		Logger:        logger,
	}
	manager := trigger.NewManager(connector.Start, cfg.RetryDelay)
	manager.Reporter = reporter
	defer manager.Stop()

	functions, events, err := watchFunctions(ctx)
	if err != nil {
		return err
	}
	logger.InfoContext(ctx, "function-trigger-dispatcher: started", "resync_interval", cfg.SyncInterval)
	trigger.SyncLoop(ctx, func(ctx context.Context) ([]trigger.Spec, error) {
		return trigger.ListSpecs(ctx, functions)
	}, manager, events, cfg.SyncInterval, logger)
	return nil
}

// dialPubSub connects to PubSub Service's tenant API as the dispatcher's own ServiceAccount. With a
// Platform CA the connection and the token request are both TLS (pkg/platformtls).
func dialPubSub(ctx context.Context, cfg config) (pubsubv1.PubSubServiceClient, error) {
	trust, err := platformtls.Load(cfg.PlatformCAFile)
	if err != nil {
		return nil, err
	}
	client, err := svcauth.DialClient(trust.Context(ctx), cfg.PubSubAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		pubsubv1.NewPubSubServiceClient, trust.DialOptions()...)
	if err != nil {
		return nil, fmt.Errorf("dial pubsub: %w", err)
	}
	return client, nil
}

// natsDialer connects with a user JWT; the server's nonce is signed with the
// credential's NKey, whose private half never leaves this process.
func natsDialer(tlsFirst bool) trigger.DialFunc {
	return func(serverURL, userJWT, inboxPrefix string, sign nats.SignatureHandler) (*nats.Conn, error) {
		opts := []nats.Option{
			nats.UserJWT(func() (string, error) { return userJWT, nil }, sign),
			nats.Name("function-trigger-dispatcher"),
			nats.CustomInboxPrefix(inboxPrefix),
			// The credential is short-lived and the Connector replaces the
			// connection before it expires, so a reconnect must not outlive it.
			nats.MaxReconnects(3),
		}
		if tlsFirst {
			opts = append(opts, nats.TLSHandshakeFirst())
		}
		return nats.Connect(serverURL, opts...)
	}
}
