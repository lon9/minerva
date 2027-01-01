// Command routing-controller runs the controller-runtime manager that realizes
// each CustomDomain CRD in a workload cluster: a cert-manager Certificate and,
// once it is issued, a Traefik IngressRoute (ADR-0103, ADR-0105). It exposes no
// gRPC service; the tenant-facing API is routing-admin.
package main

import (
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
	"github.com/lon9/minerva/pkg/reconcileconc"
	"github.com/lon9/minerva/services/routing"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "routing-controller:", err)
		os.Exit(1)
	}
}

// observabilityFlushTimeout bounds the final metrics flush on exit.
const observabilityFlushTimeout = 10 * time.Second

func run() error {
	cfg := loadConfig(os.Getenv)
	ctrl.SetLogger(zap.New())
	ctx := ctrl.SetupSignalHandler()

	stopObservability, err := observability.Start(ctx, slog.Default(), observability.Config{
		ServiceName:    "routing-controller",
		ServiceVersion: observability.BuildInfoVersion(),
	}, observabilityFlushTimeout)
	if err != nil {
		return fmt.Errorf("init observability: %w", err)
	}
	defer stopObservability()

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
	}, os.Getenv, "routing-controller.paas.dev")
	if err != nil {
		return err
	}
	// The reconciler reads only status.route of the Application / Function it points at, so the
	// cache keeps just that (IMP-19, SCALE-004).
	mgrOpts.Cache, err = ctrlcache.Options(ctrlcache.RouteOnlyApplication(), ctrlcache.RouteOnlyFunction())
	if err != nil {
		return err
	}
	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), mgrOpts)
	if err != nil {
		return fmt.Errorf("create manager: %w", err)
	}
	workers, err := reconcileconc.FromEnv(os.Getenv, "custom-domain")
	if err != nil {
		return err
	}
	reconciler := &routing.CustomDomainReconciler{Client: mgr.GetClient(), IssuerName: cfg.IssuerName, MaxConcurrentReconciles: workers}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("setup CustomDomainReconciler: %w", err)
	}
	if err := crdmetrics.Register(otel.Meter("github.com/lon9/minerva/cmd/routing-controller"), mgr.GetClient(), []crdmetrics.Kind{
		{Name: "CustomDomain", GVK: paasv1beta1.GroupVersion.WithKind("CustomDomain")},
	}, slog.Default()); err != nil {
		return err
	}
	if err := mgr.Add(crdmetrics.NewMetricsServer(cfg.MetricsAddr)); err != nil {
		return fmt.Errorf("add metrics server: %w", err)
	}
	return mgr.Start(ctx)
}
