// Command storage-admin is Storage Service's process entrypoint
// (docs/design/storage-service-design.md 2章). It serves StorageService, a Connect
// handler that creates and reads Bucket CRDs directly in the cluster (there is
// no database), plus ServiceOperatorService and StoragePlatformAdminService
// (ADR-0092) on a second internal-only listener. Creating the tenant SeaweedFS
// buckets is the separate storage-controller process's job; the internal
// system buckets are created here, on request of the service that owns them.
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
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authz"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/httpserve"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/statusauth"
	"github.com/lon9/minerva/pkg/svcoperator"
	"github.com/lon9/minerva/pkg/taskowner"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/proto/paas/storage/v1/storagev1connect"
	"github.com/lon9/minerva/services/storage"
)

// observabilityFlushTimeout bounds the final trace/metric flush, which runs
// last, after the drain and the audit/notification flushes.
const observabilityFlushTimeout = 5 * time.Second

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
		logger.Error("storage-admin: fatal", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}

	stopObservability, err := observability.Start(ctx, logger, observability.Config{
		ServiceName:    "storage-admin",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	kube, err := newKubeClient()
	if err != nil {
		return err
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
	auditlog.AnnounceRecording(ctx, logger, "storage-admin", cfg.AuditWriterAddr, cfg.AuditSourceService, "STORAGE_ADMIN_AUDIT_WRITER_ADDR", "no Storage events are recorded")
	defer auditlog.ShutdownOnExit(ctx, logger, "storage-admin", shutdownAudit)

	// Same shape as the audit recorder above.
	notificationRecorder, shutdownNotifications, err := newNotificationRecorder(ctx, cfg, logger)
	if err != nil {
		return err
	}
	platformevents.AnnouncePublishing(ctx, logger, "storage-admin", cfg.NotificationWorkerAddr, cfg.NotificationSourceService, "STORAGE_ADMIN_NOTIFICATION_WORKER_ADDR", "no Storage events are published")
	defer platformevents.ShutdownOnExit(ctx, logger, "storage-admin", shutdownNotifications)

	// StorageCells and their Secrets are read live through the Kubernetes
	// client; the cell's client is rebuilt when either changes (ADR-0148).
	cells := storage.NewCellClients(kube, kube, buildCellClient)
	storageService := storage.NewService(kube, storage.WithCells(cells), storage.WithMaxBuckets(cfg.MaxBucketsPerProject))
	taskChecker, err := taskowner.Dial(ctx, cfg.ProjectPlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, "minerva-gateway")
	if err != nil {
		return err
	}
	server := storage.NewServer(storageService, authzClient, storage.WithAuditRecorder(auditRecorder),
		storage.WithCredentialBroker(storageService), storage.WithObjects(storageService),
		storage.WithNotificationRecorder(notificationRecorder), storage.WithTaskChecker(taskChecker))

	if err := startOrphanReport(ctx, cfg, kube, logger); err != nil {
		return err
	}

	serviceInterceptor, err := observability.NewConnectOtelInterceptor("storage-admin")
	if err != nil {
		return err
	}
	serviceServer := connect.NewServer(serviceInterceptor)
	storagev1connect.RegisterStorageServiceHandler(serviceServer, server)
	httpServer := httpserve.NewServer(newHTTPMux(serviceServer))
	// "tcp4" for the WSL2/Docker Desktop localhost-forwarding reason
	// documented in cmd/iam-admin/main.go.
	listener, err := net.Listen("tcp4", cfg.HTTPAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.HTTPAddr, err)
	}

	operatorInterceptor, err := observability.NewConnectOtelInterceptor("storage-admin", otelconnect.WithTrustRemote())
	if err != nil {
		_ = listener.Close()
		return err
	}
	// The internal listener's guards trust ForwardAuth's status headers, so a pod
	// that reaches it directly must not be able to forge them (ADR-0141, IMP-69).
	statusVerifier, err := statusauth.FromEnv(ctx, "STORAGE_ADMIN", os.Getenv)
	if err != nil {
		_ = listener.Close()
		return err
	}
	reverify := caller.ReverifyInterceptor(statusVerifier)
	operatorServer := connect.NewServer(operatorInterceptor, reverify, svcoperator.BindingInterceptor())
	serviceoperatorv1connect.RegisterServiceOperatorServiceHandler(operatorServer, storage.NewServiceOperatorServer(storageService))
	// System buckets always live in the default cell.
	systemBuckets := storage.NewDefaultCellSystemBucketService(cells,
		storage.WithBucketLocker(storage.NewLeaseLocker(kube, cfg.LockNamespace)))
	platformServer := connect.NewServer(operatorInterceptor, reverify, storage.BindingInterceptor())
	storagev1connect.RegisterStoragePlatformAdminServiceHandler(platformServer, storage.NewPlatformServer(systemBuckets, storage.WithTenantBucketCredentials(storageService)))
	operatorHTTPServer := httpserve.NewServer(newInternalMux(operatorServer, platformServer))
	operatorListener, err := net.Listen("tcp4", cfg.ServiceOperatorHTTPAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen on %s: %w", cfg.ServiceOperatorHTTPAddr, err)
	}
	logger.InfoContext(ctx, "storage-admin: ServiceOperatorService and StoragePlatformAdminService HTTP listening (ADR-0029, ADR-0092: must stay off the public Traefik entrypoint)", "addr", cfg.ServiceOperatorHTTPAddr)
	logger.InfoContext(ctx, "storage-admin: HTTP listening", "addr", cfg.HTTPAddr)

	return httpserve.All(ctx, cfg.ShutdownTimeout,
		httpserve.Endpoint{Server: httpServer, Listener: listener},
		httpserve.Endpoint{Server: operatorHTTPServer, Listener: operatorListener},
	)
}

// newKubeClient builds the controller-runtime client used to read and write
// Bucket CRDs and the storage Namespaces, from the standard KUBECONFIG /
// in-cluster configuration.
func newKubeClient() (client.Client, error) {
	return kubeclient.New()
}

// newHTTPMux serves the tenant StorageService plus a /metrics scrape endpoint. It
// never routes ServiceOperatorService.
func newHTTPMux(server *connect.Server) *http.ServeMux {
	return observability.NewConnectServiceMux(server)
}

// newInternalMux serves the given internal services and nothing else: no
// /metrics and no tenant StorageService. They are guarded by platform status
// claims alone (trusted_system_service), so the mux must stay off the public
// listener.
func newInternalMux(servers ...*connect.Server) *http.ServeMux {
	return observability.NewConnectInternalMux(servers...)
}
