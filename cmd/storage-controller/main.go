// Command storage-controller runs the controller-runtime manager that makes
// the SeaweedFS bucket behind each Bucket CRD exist (versioned) and purges it
// after the soft-delete grace period. Its only gRPC service is
// UsageSourceService (ADR-0123) on an internal-only listener, because it owns
// the usage scan; the tenant-facing API is storage-admin.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"go.opentelemetry.io/otel"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/crdmetrics"
	"github.com/lon9/minerva/pkg/leaderelect"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
	"github.com/lon9/minerva/services/storage"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "storage-controller:", err)
		os.Exit(1)
	}
}

const (
	// observabilityFlushTimeout bounds the final metrics flush on exit.
	observabilityFlushTimeout = 10 * time.Second
	// notificationShutdownTimeout bounds the final flush of queued notifications on exit.
	notificationShutdownTimeout = 10 * time.Second
	// defaultNotificationSourceService is the service_name of the Storage
	// Service's trusted ServiceAccount, which storage-controller shares with
	// storage-admin (the worker rejects any other source_service for it).
	defaultNotificationSourceService = "storage"
)

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	notificationCfg, err := platformevents.SenderConfigFromEnv(os.Getenv, "STORAGE_CONTROLLER", defaultNotificationSourceService)
	if err != nil {
		return err
	}
	ctrl.SetLogger(zap.New())
	ctx := ctrl.SetupSignalHandler()

	stopObservability, err := observability.Start(ctx, slog.Default(), observability.Config{
		ServiceName:    "storage-controller",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	notificationCfg.Logger = slog.Default()
	notifications, shutdownNotifications, err := platformevents.Connect(ctx, notificationCfg)
	if err != nil {
		return fmt.Errorf("connect notification-worker: %w", err)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notificationShutdownTimeout)
		defer cancel()
		if err := shutdownNotifications(flushCtx); err != nil {
			slog.Error("storage-controller: notification client shutdown; queued events may be lost", "error", err)
		}
	}()

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return err
	}
	if err := paasv1beta1.AddToScheme(scheme); err != nil {
		return err
	}
	mgrOpts, err := leaderelect.Apply(ctrl.Options{
		Scheme: scheme,
		// crdmetrics.MetricsServer serves /metrics (with controller-runtime's registry) instead.
		Metrics: metricsserver.Options{BindAddress: "0"},
	}, os.Getenv, "storage-controller.paas.dev")
	if err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), mgrOpts)
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	// StorageCells come from the informer cache; their Secrets are read live so
	// the process needs no cluster-wide Secret watch and follows key rotation.
	cells := storage.NewCellClients(mgr.GetClient(), mgr.GetAPIReader(), buildCellClient)
	cellMetrics, err := storage.NewCellMetrics(otel.Meter(storage.OTelMeterName))
	if err != nil {
		return err
	}
	reconciler := &storage.BucketReconciler{
		Client:        mgr.GetClient(),
		Cells:         cells,
		CellMetrics:   cellMetrics,
		GracePeriod:   cfg.DeletionGracePeriod,
		Notifications: notifications,
	}
	if reconciler.MaxConcurrentReconciles, err = reconcileconc.FromEnv(os.Getenv, "bucket"); err != nil {
		return err
	}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup BucketReconciler: %w", err)
	}
	if err := crdmetrics.Register(otel.Meter("github.com/lon9/minerva/cmd/storage-controller"), mgr.GetClient(), []crdmetrics.Kind{
		{Name: "Bucket", GVK: paasv1beta1.GroupVersion.WithKind("Bucket")},
	}, slog.Default()); err != nil {
		return err
	}
	usage := storage.NewUsageCollector(mgr.GetAPIReader(), cells, slog.Default())
	if err := usage.Register(otel.Meter(storage.OTelMeterName)); err != nil {
		return err
	}
	// The scan reads Bucket CRDs live through the API reader, so it needs no
	// informer cache and can start as soon as the manager does.
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		usage.Run(ctx, storage.UsageRefreshInterval)
		return nil
	})); err != nil {
		return fmt.Errorf("add usage collector: %w", err)
	}
	usageSource, err := usageServer(cfg.UsageHTTPAddr, usage)
	if err != nil {
		return err
	}
	if err := mgr.Add(usageSource); err != nil {
		return fmt.Errorf("add usage source server: %w", err)
	}
	if err := mgr.Add(crdmetrics.NewMetricsServer(cfg.MetricsAddr)); err != nil {
		return fmt.Errorf("add metrics server: %w", err)
	}
	return mgr.Start(ctx)
}
