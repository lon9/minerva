// Command registry-s3-credentials is the credential sidecar in zot's Pod
// (ADR-0093). zot's S3 driver (aws-sdk-go v1) cannot renew static keys, so zot
// is pointed at this loopback endpoint through AWS_CONTAINER_CREDENTIALS_FULL_URI
// and the SDK refetches short-lived STS credentials from it. The credentials
// come from StoragePlatformAdminService.GetSystemBucketCredentials, called as
// registry-admin's trusted system service so the bucket is sys-registry-blobs.
//
// `registry-s3-credentials probe` is the startup probe: it exits 0 once the
// running sidecar can serve credentials.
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
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/registry"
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
	if len(os.Args) > 1 && os.Args[1] == "probe" {
		err = runProbe(ctx)
	} else {
		err = run(ctx, logger)
	}
	stop()
	if err != nil {
		logger.Error("registry-s3-credentials: fatal", "error", err)
		os.Exit(1)
	}
}

func runProbe(ctx context.Context) error {
	addr := os.Getenv("REGISTRY_S3_CREDENTIALS_LISTEN_ADDR")
	if addr == "" {
		addr = defaultListenAddr
	}
	return probe(ctx, addr)
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	storageClient, err := svcauth.DialClient(ctx, cfg.StoragePlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		storagev1.NewStoragePlatformAdminServiceClient)
	if err != nil {
		return fmt.Errorf("dial storage platform admin: %w", err)
	}

	source := registry.NewS3CredentialSource(storageClient)
	mux := http.NewServeMux()
	mux.Handle("/credentials", registry.NewS3CredentialsHandler(source, logger))

	// "tcp", not "tcp4": the address is validated as a loopback IP and may be ::1.
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.ListenAddr, err)
	}
	logger.InfoContext(ctx, "registry-s3-credentials: listening (loopback only, no authorization: ADR-0093 Decision 4)", "addr", listener.Addr().String())

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpserve.NewServer(mux), Listener: listener},
	)
}
