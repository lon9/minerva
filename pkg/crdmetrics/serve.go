package crdmetrics

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

const (
	readHeaderTimeout = 10 * time.Second
	shutdownTimeout   = 5 * time.Second
)

// MetricsServer serves /metrics for a controller-runtime manager. The manager's
// built-in metrics server only exposes controller-runtime's own registry, so the
// OTel-exported metrics (paas_crd_objects) registered in the default Prometheus
// registry would never be scraped; this one serves both. Add it to the manager
// and set the manager's own metrics BindAddress to "0".
type MetricsServer struct{ addr string }

func NewMetricsServer(addr string) *MetricsServer { return &MetricsServer{addr: addr} }

// NeedLeaderElection reports false so every replica serves /metrics, including a
// standby waiting on the leader Lease (the manager starts leader-only runnables
// after the election otherwise, leaving the port closed and its probes failing).
func (*MetricsServer) NeedLeaderElection() bool { return false }

// gatherBoth merges the default and controller-runtime registries. Families in
// both (the Go runtime and process collectors) are taken from the default one:
// prometheus.Gatherers would fail the whole scrape on the duplicate.
var gatherBoth = prometheus.GathererFunc(func() ([]*dto.MetricFamily, error) {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(families))
	for _, f := range families {
		seen[f.GetName()] = struct{}{}
	}
	ctrlFamilies, err := ctrlmetrics.Registry.Gather()
	if err != nil {
		return families, err
	}
	for _, f := range ctrlFamilies {
		if _, dup := seen[f.GetName()]; !dup {
			families = append(families, f)
		}
	}
	return families, nil
})

// Start blocks until ctx is cancelled (nil) or serving fails.
func (s *MetricsServer) Start(ctx context.Context) error {
	lis, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("crdmetrics: listen on %s: %w", s.addr, err)
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(gatherBoth, promhttp.HandlerOpts{}))
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: readHeaderTimeout}

	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(lis) }()
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
