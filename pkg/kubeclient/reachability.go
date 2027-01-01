package kubeclient

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"k8s.io/client-go/discovery"
)

const (
	// ReachableMetricName is 1 for a workload cluster this replica can use and
	// 0 for one it cannot (ADR-0147). Prometheus shows it as
	// minerva_kube_cluster_reachable{cluster,fingerprint}. fingerprint is the
	// SHA-256 of the kubeconfig the probe used (empty for a cluster not read from
	// a directory), so a caller can wait until a replica has loaded a given
	// connection. A replica reports only the clusters it knows, so a cluster it
	// does not know has no series.
	ReachableMetricName = "minerva.kube.cluster.reachable"

	// OTelMeterName is the meter the reachability gauge belongs to.
	OTelMeterName = "github.com/lon9/minerva/pkg/kubeclient"

	reachabilityInterval = 30 * time.Second
	reachabilityTimeout  = 10 * time.Second

	// reachabilityPath is API discovery, which Kubernetes serves to
	// authenticated callers only. /version and the health endpoints are open to
	// anonymous callers, so a missing token would still look reachable there.
	reachabilityPath = "/api"
)

// reachability probes every cluster of a Registry and keeps the last results
// for the gauge, so that a scrape never waits on an apiserver.
type reachability struct {
	registry *Registry
	timeout  time.Duration
	logger   *slog.Logger

	mu      sync.Mutex
	results map[string]probeResult
}

type probeResult struct {
	ok          bool
	fingerprint string
}

func newReachability(r *Registry, meter metric.Meter, timeout time.Duration, logger *slog.Logger) (*reachability, error) {
	m := &reachability{registry: r, timeout: timeout, logger: logger, results: map[string]probeResult{}}
	_, err := meter.Int64ObservableGauge(ReachableMetricName,
		metric.WithDescription("Whether this replica reaches the workload cluster with its own credentials (1) or not (0)"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			for id, res := range m.snapshot() {
				var v int64
				if res.ok {
					v = 1
				}
				o.Observe(v, metric.WithAttributes(
					attribute.String("cluster", id), attribute.String("fingerprint", res.fingerprint)))
			}
			return nil
		}))
	if err != nil {
		return nil, fmt.Errorf("kubeclient: register reachability gauge: %w", err)
	}
	return m, nil
}

// StartReachabilityProbe exports ReachableMetricName on meter and probes every
// configured cluster, at once and then periodically, until ctx ends. It does
// not wait for the first results, and a cluster has no series before its first.
// An unreachable cluster is only reported: it never fails the caller.
func (r *Registry) StartReachabilityProbe(ctx context.Context, meter metric.Meter, logger *slog.Logger) error {
	m, err := newReachability(r, meter, reachabilityTimeout, logger)
	if err != nil {
		return err
	}
	go m.run(ctx, reachabilityInterval)
	return nil
}

func (m *reachability) run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		m.probeAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// probeAll probes the clusters concurrently, so that one that does not answer
// delays no other, and returns when all of them have a result.
func (m *reachability) probeAll(ctx context.Context) {
	ids := m.registry.ClusterIDs()
	m.forgetExcept(ids)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			// Read before probing: the probe builds its config from the file this
			// fingerprint names, or a newer one, never an older one.
			fingerprint := m.registry.Fingerprint(id)
			err := m.probe(ctx, id)
			// A probe cut short by the caller says nothing about the cluster.
			if ctx.Err() != nil {
				return
			}
			m.record(ctx, id, fingerprint, err)
		})
	}
	wg.Wait()
}

// forgetExcept drops the results of clusters no longer in the Registry, so a
// removed cluster stops being reported instead of keeping its last value.
func (m *reachability) forgetExcept(ids []string) {
	keep := make(map[string]bool, len(ids))
	for _, id := range ids {
		keep[id] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.results {
		if !keep[id] {
			delete(m.results, id)
		}
	}
}

func (m *reachability) probe(ctx context.Context, clusterID string) error {
	cfg, err := m.registry.RESTConfig(clusterID)
	if err != nil {
		return err
	}
	cfg.Timeout = m.timeout
	disco, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		return fmt.Errorf("build discovery client: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	if err := disco.RESTClient().Get().AbsPath(reachabilityPath).MaxRetries(0).Do(ctx).Error(); err != nil {
		return fmt.Errorf("get %s: %w", reachabilityPath, err)
	}
	return nil
}

// record stores a result and logs it when it differs from the last one.
func (m *reachability) record(ctx context.Context, clusterID, fingerprint string, err error) {
	m.mu.Lock()
	last, seen := m.results[clusterID]
	previous := last.ok
	m.results[clusterID] = probeResult{ok: err == nil, fingerprint: fingerprint}
	m.mu.Unlock()
	switch {
	case err != nil && (!seen || previous):
		m.logger.WarnContext(ctx, "kubeclient: workload cluster is unreachable", "cluster", clusterID, "error", err)
	case err == nil && seen && !previous:
		m.logger.InfoContext(ctx, "kubeclient: workload cluster is reachable again", "cluster", clusterID)
	}
}

func (m *reachability) snapshot() map[string]probeResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.results)
}
