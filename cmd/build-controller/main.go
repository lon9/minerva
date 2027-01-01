// Command build-controller runs the controller-runtime manager that turns Build
// CRDs into sandboxed build Pods. It exposes no gRPC service; build-admin owns
// the CRUD API (docs/design/application-execution-design.md, ch.2).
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
	"github.com/lon9/minerva/pkg/crdmetrics"
	"github.com/lon9/minerva/pkg/ctrlcache"
	"github.com/lon9/minerva/pkg/leaderelect"
	"github.com/lon9/minerva/pkg/observability"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/platformtls"
	"github.com/lon9/minerva/pkg/reconcileconc"
	"github.com/lon9/minerva/services/build"
	"github.com/lon9/minerva/services/function"
	"github.com/lon9/minerva/services/release"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "build-controller:", err)
		os.Exit(1)
	}
}

const (
	// observabilityFlushTimeout bounds the final metrics flush on exit.
	observabilityFlushTimeout = 10 * time.Second
	// notificationShutdownTimeout bounds the final flush of queued notifications on exit.
	notificationShutdownTimeout = 10 * time.Second
	// defaultNotificationSourceService is the service_name of the Build
	// Service's trusted ServiceAccount, which build-controller shares with
	// build-admin (the worker rejects any other source_service for it).
	defaultNotificationSourceService = "build"
)

func run() error {
	cfg, err := loadBuildControllerConfig(os.Getenv)
	if err != nil {
		return err
	}
	notificationCfg, err := platformevents.SenderConfigFromEnv(os.Getenv, "BUILD_CONTROLLER", defaultNotificationSourceService)
	if err != nil {
		return err
	}
	ctrl.SetLogger(zap.New())
	ctx := ctrl.SetupSignalHandler()

	stopObservability, err := observability.Start(ctx, slog.Default(), observability.Config{
		ServiceName:    "build-controller",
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
			slog.Error("build-controller: notification client shutdown; queued events may be lost", "error", err)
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
	}, os.Getenv, "build-controller.paas.dev")
	if err != nil {
		return err
	}
	// Only Build Pods are watched; every other Pod in the cluster stays out of the cache.
	mgrOpts.Cache, err = ctrlcache.Options(ctrlcache.PodsWithLabel(paasv1beta1.LabelBuildID))
	if err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), mgrOpts)
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	onCleanupLeaked, err := newCleanupLeakedHook(otel.Meter("github.com/lon9/minerva/cmd/build-controller"))
	if err != nil {
		return fmt.Errorf("create cleanup leak counter: %w", err)
	}
	onBuildFinished, err := newBuildSecondsHook(otel.Meter("github.com/lon9/minerva/cmd/build-controller"))
	if err != nil {
		return fmt.Errorf("create build seconds counter: %w", err)
	}
	reconciler := &build.BuildReconciler{
		Client: mgr.GetClient(), APIReader: mgr.GetAPIReader(), Scheme: scheme, Config: cfg,
		OnCleanupLeaked: onCleanupLeaked, OnBuildFinished: onBuildFinished, Notifications: notifications,
	}
	pushTokens, err := loadRegistryTokenClient(os.Getenv)
	if err != nil {
		return err
	}
	if pushTokens != nil {
		reconciler.PushTokens = pushTokens
		ownResolver, err := loadOwnDigestResolver(os.Getenv, cfg.RegistryHost, pushTokens)
		if err != nil {
			return err
		}
		if ownResolver != nil {
			reconciler.OwnDigestResolver = ownResolver
		}
	} else {
		slog.Warn("build-controller: registry token settings unset; the push step has no registry credentials")
	}
	digestResolver, err := loadDigestResolver(os.Getenv)
	if err != nil {
		return err
	}
	if digestResolver != nil {
		reconciler.DigestResolver = digestResolver
	} else {
		slog.Warn("build-controller: PLATFORM_ALLOWED_IMAGE_REGISTRIES unset; external existing images are not pinned to a digest")
	}
	// Set in a workload-only cluster: the Platform connections below then go to its workload
	// entryPoint over TLS (the notification sender reads the same variable).
	platformTrust, err := platformtls.Load(os.Getenv("BUILD_CONTROLLER_PLATFORM_CA_FILE"))
	if err != nil {
		return err
	}
	tagDeleter, err := loadTagDeleterConfig(os.Getenv)
	if err != nil {
		return err
	}
	if tagDeleter != nil {
		if reconciler.TagDeleter, err = newTagDeleter(ctx, tagDeleter, platformTrust); err != nil {
			return err
		}
	} else {
		slog.Warn("build-controller: registry admin address unset; a deleted Build's pushed tag is not removed")
	}
	logArchive, err := loadLogArchiveConfig(os.Getenv)
	if err != nil {
		return err
	}
	if logArchive != nil {
		podLogs, logStore, sources, err := newLogArchive(ctx, logArchive, mgr.GetConfig(), platformTrust)
		if err != nil {
			return err
		}
		reconciler.PodLogs, reconciler.LogStore, reconciler.Sources = podLogs, logStore, sources
		if reconciler.SourceFetchURL, err = sourceFetchURL(os.Getenv); err != nil {
			return err
		}
	} else {
		slog.Warn("build-controller: log archive settings unset; Build logs are not archived")
	}
	githubTokens, err := loadGitHubTokensConfig(os.Getenv)
	if err != nil {
		return err
	}
	if githubTokens != nil {
		if reconciler.GitHubTokens, err = newGitHubTokens(ctx, githubTokens, platformTrust); err != nil {
			return err
		}
	} else {
		slog.Warn("build-controller: BUILD_CONTROLLER_APPLICATION_PLATFORM_ADDR unset; Builds of github-app Git credentials fail")
	}
	if reconciler.MaxConcurrentReconciles, err = reconcileconc.FromEnv(os.Getenv, "build"); err != nil {
		return err
	}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup BuildReconciler: %w", err)
	}
	autoRelease := &release.AutoReleaseReconciler{Service: release.NewService(mgr.GetClient())}
	if autoRelease.MaxConcurrentReconciles, err = reconcileconc.FromEnv(os.Getenv, "auto-release"); err != nil {
		return err
	}
	if err := autoRelease.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup AutoReleaseReconciler: %w", err)
	}
	functionDeploy := &function.DeployReconciler{Deployer: function.NewDeployer(mgr.GetClient(), function.WithDeployNotifier(notifications))}
	if functionDeploy.MaxConcurrentReconciles, err = reconcileconc.FromEnv(os.Getenv, "function-deploy"); err != nil {
		return err
	}
	if err := functionDeploy.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup function DeployReconciler: %w", err)
	}
	if err := crdmetrics.Register(otel.Meter("github.com/lon9/minerva/cmd/build-controller"), mgr.GetClient(), []crdmetrics.Kind{
		{Name: "Build", GVK: paasv1beta1.GroupVersion.WithKind("Build")},
	}, slog.Default()); err != nil {
		return err
	}
	if err := registerLogArchiveFailing(otel.Meter("github.com/lon9/minerva/cmd/build-controller"), mgr.GetClient(), slog.Default()); err != nil {
		return err
	}
	if err := mgr.Add(crdmetrics.NewMetricsServer(metricsAddr())); err != nil {
		return fmt.Errorf("add metrics server: %w", err)
	}
	return mgr.Start(ctx)
}

// metricsAddr is where /metrics is served (BUILD_CONTROLLER_METRICS_ADDR; the default differs
// from the orchestrator's so both can run on one dev host).
func metricsAddr() string {
	if addr := os.Getenv("BUILD_CONTROLLER_METRICS_ADDR"); addr != "" {
		return addr
	}
	return ":9092"
}
