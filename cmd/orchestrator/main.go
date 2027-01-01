// Command orchestrator runs the controller-runtime manager that reconciles
// paas.dev CRDs into Kubernetes workloads. It exposes no gRPC service.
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
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/crdmetrics"
	"github.com/lon9/minerva/pkg/ctrlcache"
	"github.com/lon9/minerva/pkg/leaderelect"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
	"github.com/lon9/minerva/services/orchestrator"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "orchestrator:", err)
		os.Exit(1)
	}
}

// notificationShutdownTimeout bounds the final flush of queued notifications on exit.
const notificationShutdownTimeout = 10 * time.Second

// observabilityFlushTimeout bounds the final metrics flush on exit.
const observabilityFlushTimeout = 10 * time.Second

func run() error {
	cfg, err := loadOrchestratorConfig(os.Getenv)
	if err != nil {
		return err
	}
	notificationCfg, err := loadNotificationConfig(os.Getenv)
	if err != nil {
		return err
	}
	ctrl.SetLogger(zap.New())
	ctx := ctrl.SetupSignalHandler()

	stopObservability, err := observability.Start(ctx, slog.Default(), observability.Config{
		ServiceName:    "orchestrator",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

	auditCfg, err := loadAuditConfig(os.Getenv)
	if err != nil {
		return err
	}
	auditCfg.Logger = slog.Default()
	auditRecorder, shutdownAudit, err := auditlog.Connect(ctx, auditCfg)
	if err != nil {
		return fmt.Errorf("connect audit-writer: %w", err)
	}
	auditlog.AnnounceRecording(ctx, slog.Default(), "orchestrator", auditCfg.WriterAddr, auditCfg.SourceService, "ORCHESTRATOR_AUDIT_WRITER_ADDR", "no Namespace, RoleBinding or NetworkPolicy changes are recorded")
	defer auditlog.ShutdownOnExit(ctx, slog.Default(), "orchestrator", shutdownAudit)

	notificationCfg.Logger = slog.Default()
	notifications, shutdownNotifications, err := platformevents.Connect(ctx, notificationCfg)
	if err != nil {
		return fmt.Errorf("connect notification-worker: %w", err)
	}
	defer func() {
		flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notificationShutdownTimeout)
		defer cancel()
		if err := shutdownNotifications(flushCtx); err != nil {
			slog.Error("orchestrator: notification client shutdown; queued events may be lost", "error", err)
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
	}, os.Getenv, "orchestrator.paas.dev")
	if err != nil {
		return err
	}
	// Only the Pods of workloads (Applications, Functions, Jobs: all carry the workload-kind label) are read
	// or watched; the rest of the cluster's Pods stay out of the cache. Keying on the Application label alone
	// hid a Function's crash-looping Pod from its reconciler (IMP-57).
	mgrOpts.Cache, err = ctrlcache.Options(ctrlcache.PodsWithLabel(paasv1beta1.LabelWorkloadKind))
	if err != nil {
		return err
	}
	restCfg := ctrl.GetConfigOrDie()
	if err := orchestrator.CheckAPIServerExcluded(restCfg.Host, cfg.EgressDenyCIDRs); err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(restCfg, mgrOpts)
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	workers := map[string]int{}
	for _, name := range []string{"environment", "application", "function", "job", "database", "kv", "workspace"} {
		n, err := reconcileconc.FromEnv(os.Getenv, name)
		if err != nil {
			return err
		}
		workers[name] = n
	}
	if err := (&orchestrator.EnvironmentReconciler{MaxConcurrentReconciles: workers["environment"], Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), Config: cfg, Audit: auditRecorder}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup EnvironmentReconciler: %w", err)
	}
	if err := (&orchestrator.ApplicationReconciler{MaxConcurrentReconciles: workers["application"], Client: mgr.GetClient(), Config: cfg, Notifications: notifications}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup ApplicationReconciler: %w", err)
	}
	if cfg.KnativeEnabled {
		if err := (&orchestrator.FunctionReconciler{MaxConcurrentReconciles: workers["function"], Client: mgr.GetClient(), Config: cfg, Notifications: notifications}).SetupWithManager(mgr); err != nil {
			return fmt.Errorf("setup FunctionReconciler: %w", err)
		}
	} else if err := (&orchestrator.FunctionUnavailableReconciler{Client: mgr.GetClient()}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup FunctionUnavailableReconciler: %w", err)
	}
	if err := (&orchestrator.JobReconciler{MaxConcurrentReconciles: workers["job"], Client: mgr.GetClient(), Config: cfg}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup JobReconciler: %w", err)
	}
	if err := (&orchestrator.VolumeReconciler{MaxConcurrentReconciles: workers["volume"], Client: mgr.GetClient(), Config: cfg, APIReader: mgr.GetAPIReader()}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup VolumeReconciler: %w", err)
	}
	if cfg.KVEnabled {
		if err := (&orchestrator.KVStoreReconciler{MaxConcurrentReconciles: workers["kv"], Client: mgr.GetClient(), Config: cfg, Notifications: notifications}).SetupWithManager(mgr); err != nil {
			return fmt.Errorf("setup KVStoreReconciler: %w", err)
		}
	}
	if cfg.WorkspacesEnabled {
		if err := (&orchestrator.WorkspaceReconciler{MaxConcurrentReconciles: workers["workspace"], Client: mgr.GetClient(), APIReader: mgr.GetAPIReader()}).SetupWithManager(mgr); err != nil {
			return fmt.Errorf("setup WorkspaceReconciler: %w", err)
		}
	}
	if cfg.DatabaseEnabled {
		if err := (&orchestrator.DatabaseReconciler{MaxConcurrentReconciles: workers["database"], Client: mgr.GetClient(), Config: cfg, Notifications: notifications}).SetupWithManager(mgr); err != nil {
			return fmt.Errorf("setup DatabaseReconciler: %w", err)
		}
		// The API reader, not the cache: listing tombstones through the cache would make an
		// informer over every ConfigMap in the cluster.
		if err := mgr.Add(&orchestrator.DatabaseTombstoneSweeper{Client: mgr.GetClient(), Reader: mgr.GetAPIReader()}); err != nil {
			return fmt.Errorf("add DatabaseTombstoneSweeper: %w", err)
		}
	}
	if err := crdmetrics.Register(otel.Meter("github.com/lon9/minerva/cmd/orchestrator"), mgr.GetClient(), crdMetricKinds(cfg.KnativeEnabled), slog.Default()); err != nil {
		return err
	}
	if err := mgr.Add(crdmetrics.NewMetricsServer(metricsAddr())); err != nil {
		return fmt.Errorf("add metrics server: %w", err)
	}
	return mgr.Start(ctx)
}

// metricsAddr is where /metrics is served (ORCHESTRATOR_METRICS_ADDR; the default differs
// from build-controller's so both can run on one dev host).
func metricsAddr() string {
	if addr := os.Getenv("ORCHESTRATOR_METRICS_ADDR"); addr != "" {
		return addr
	}
	return ":9091"
}

// crdMetricKinds lists the kinds counted by paas_crd_objects. With Knative on,
// it adds Function, FunctionVersion and Knative's Revision: Revisions per
// Function should stay near the orchestrator's functionRevisionRetention, so a
// growing ratio flags pruneRevisions missing deletions (spike S9).
func crdMetricKinds(knativeEnabled bool) []crdmetrics.Kind {
	kinds := []crdmetrics.Kind{
		{Name: "Environment", GVK: paasv1beta1.GroupVersion.WithKind("Environment")},
		{Name: "Application", GVK: paasv1beta1.GroupVersion.WithKind("Application")},
		{Name: "Release", GVK: paasv1beta1.GroupVersion.WithKind("Release")},
		{Name: "Job", GVK: paasv1beta1.GroupVersion.WithKind("Job")},
		// A paas CRD, installed with the rest, so it is counted even when
		// DatabaseEnabled is off (the count is then simply zero).
		{Name: "Database", GVK: paasv1beta1.GroupVersion.WithKind("Database")},
		{Name: "KVStore", GVK: paasv1beta1.GroupVersion.WithKind("KVStore")},
		{Name: "Workspace", GVK: paasv1beta1.GroupVersion.WithKind("Workspace")},
	}
	if !knativeEnabled {
		return kinds
	}
	return append(kinds,
		crdmetrics.Kind{Name: "Function", GVK: paasv1beta1.GroupVersion.WithKind("Function")},
		crdmetrics.Kind{Name: "FunctionVersion", GVK: paasv1beta1.GroupVersion.WithKind("FunctionVersion")},
		crdmetrics.Kind{Name: "KnativeRevision", GVK: orchestrator.FunctionRevisionGVK},
	)
}
