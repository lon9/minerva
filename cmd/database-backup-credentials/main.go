// Command database-backup-credentials keeps the S3 credentials the Barman Cloud plugin reads in
// every Environment Namespace that holds a Database (ADR-0118 Decision 7). It runs once per
// workload cluster, as database-admin's trusted system service so the bucket is
// sys-database-backups, and rewrites a Secret next to each ObjectStore with the Storage Service's
// short-lived STS credentials before the previous set expires. It also creates the bucket.
package main

import (
	"fmt"
	"log/slog"
	"os"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/svcauth"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/database/backupcreds"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "database-backup-credentials:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	ctrl.SetLogger(zap.New())
	ctx := ctrl.SetupSignalHandler()

	trust, err := platformtls.Load(cfg.PlatformCAFile)
	if err != nil {
		return err
	}
	storageClient, err := svcauth.DialClient(trust.Context(ctx), cfg.StoragePlatformAdminAddr, cfg.HydraTokenURL, cfg.HydraClientID, cfg.HydraClientSecret, svcauth.GatewayAudience,
		storagev1.NewStoragePlatformAdminServiceClient, trust.DialOptions()...)
	if err != nil {
		return fmt.Errorf("dial storage platform admin: %w", err)
	}

	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: cfg.HealthAddr,
		// Secrets are read and written one at a time; caching them would list and watch every
		// Secret of the cluster for the sake of a handful.
		Client: client.Options{Cache: &client.CacheOptions{DisableFor: []client.Object{&corev1.Secret{}}}},
	})
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		return err
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		return err
	}
	reconciler := &backupcreds.Reconciler{
		Client:          mgr.GetClient(),
		Storage:         storageClient,
		ObjectStoreName: cfg.ObjectStoreName,
		SecretName:      cfg.SecretName,
	}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup reconciler: %w", err)
	}
	slog.Info("database-backup-credentials: starting", "objectStore", cfg.ObjectStoreName, "secret", cfg.SecretName)
	return mgr.Start(ctx)
}
