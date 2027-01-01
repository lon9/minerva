package workloadobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/usagesource"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

const (
	// ComputeCPUMeter and ComputeMemoryMeter are the Metering meters for the
	// integral of Running Pods' resource requests (ADR-0123).
	ComputeCPUMeter    = "compute_cpu"
	ComputeMemoryMeter = "compute_memory"

	// RuleEvaluationInterval is the evaluation interval of the usage recording
	// rule group (deploy/helm/prometheus/rules/project-usage-rules.yml). An hour
	// is integrated as sum_over_time(rule[1h]) * this interval, so the group and
	// this constant must change together. avg_over_time * 3600 is wrong: a
	// series vanishes while no Pod runs, so the average covers only the present
	// samples (+64.7% in the Phase 0 spike).
	RuleEvaluationInterval = 30 * time.Second

	// MaxIntervalWindow bounds one GetIntervalUsage window. Metering asks for
	// hours; the cap keeps a mistaken request from scanning days of samples.
	MaxIntervalWindow = 24 * time.Hour

	// minHeartbeatCoverage is the share of the window's rule evaluations that
	// must have run for a cluster's answer to be trusted. Below it the cluster
	// is reported as a partial failure rather than a possibly short count.
	minHeartbeatCoverage = 0.9

	// clusterQueryTimeout bounds all queries to one cluster for one call.
	clusterQueryTimeout = 30 * time.Second

	heartbeatRule = "paas:usage_rules_heartbeat"
)

// computeMeters are the meters this source declares, in the order rows are
// returned, with the rule each is integrated from and its unit.
var computeMeters = []struct{ meter, rule, unit string }{
	{ComputeCPUMeter, "paas:project_cpu_requests_cores", "core_seconds"},
	{ComputeMemoryMeter, "paas:project_memory_requests_bytes", "byte_seconds"},
}

// VectorSource runs an instant query on a workload cluster's Prometheus.
type VectorSource interface {
	QueryVector(ctx context.Context, clusterID, promQL string, at time.Time) ([]VectorSample, error)
	// RetentionSeconds is how long the cluster's Prometheus keeps data; ok is
	// false when there is no time bound.
	RetentionSeconds(ctx context.Context, clusterID string) (seconds int64, ok bool, err error)
}

// ClusterLister names the workload clusters to read (*kubeclient.Registry).
type ClusterLister interface {
	ClusterIDs() []string
}

// ComputeUsageSource implements usagesource.Backend for compute_cpu and
// compute_memory: per Project and service, the integral of Running Pods'
// requests over a period, read from every workload cluster's Prometheus
// through fixed PromQL templates (only integer seconds are interpolated).
type ComputeUsageSource struct {
	vectors  VectorSource
	clusters ClusterLister
	logger   *slog.Logger
}

var _ usagesource.Backend = (*ComputeUsageSource)(nil)

// NewComputeUsageSource reads vectors on every cluster in clusters.
func NewComputeUsageSource(vectors VectorSource, clusters ClusterLister) *ComputeUsageSource {
	return &ComputeUsageSource{vectors: vectors, clusters: clusters, logger: slog.Default()}
}

// SupportedMeters declares the two interval meters.
func (c *ComputeUsageSource) SupportedMeters() []*meteringv1.SupportedMeter {
	out := make([]*meteringv1.SupportedMeter, len(computeMeters))
	for i, m := range computeMeters {
		out[i] = &meteringv1.SupportedMeter{Meter: m.meter, Kind: meteringv1.MeterKind_METER_KIND_INTERVAL}
	}
	return out
}

// Snapshot is never called: compute declares no snapshot meter.
func (c *ComputeUsageSource) Snapshot(context.Context, []string, int, string) (*meteringv1.GetSnapshotResponse, error) {
	return nil, errors.New("workloadobs: no snapshot meters")
}

// Interval returns the usage of meters over [start, end) from every cluster.
//
// A cluster counts only when its usage rules demonstrably ran for the window
// (the heartbeat rule), because an empty result is otherwise ambiguous: no Pod
// ran (zero usage) or Prometheus lost the data (unknown). A covered cluster
// with no series for a Project means zero; an uncovered or unreachable cluster
// is a partial failure and contributes no rows at all, so Metering never
// records a short count as complete.
func (c *ComputeUsageSource) Interval(ctx context.Context, meters []string, start, end time.Time, _ int, _ string) (*meteringv1.GetIntervalUsageResponse, error) {
	window := end.Sub(start)
	if window < time.Second || window > MaxIntervalWindow {
		return nil, connect.Errorf(connect.CodeInvalidArgument,
			"window must be between 1s and %s", MaxIntervalWindow)
	}
	seconds := int64(window / time.Second)
	wanted := map[string]bool{}
	for _, m := range meters {
		wanted[m] = true
	}

	clusterIDs := append([]string(nil), c.clusters.ClusterIDs()...)
	sort.Strings(clusterIDs)
	results := make([]clusterResult, len(clusterIDs))
	var wg sync.WaitGroup
	for i, id := range clusterIDs {
		wg.Go(func() {
			results[i] = c.cluster(ctx, id, wanted, seconds, end)
		})
	}
	wg.Wait()

	resp := &meteringv1.GetIntervalUsageResponse{}
	for _, r := range results {
		if r.retention != nil {
			resp.ClusterRetentions = append(resp.ClusterRetentions, r.retention)
		}
		if r.failure != nil {
			resp.PartialFailures = append(resp.PartialFailures, r.failure)
			continue
		}
		resp.Values = append(resp.Values, r.values...)
	}
	return resp, nil
}

type clusterResult struct {
	values  []*meteringv1.IntervalValue
	failure *meteringv1.PartialFailure
	// retention is nil when the cluster's retention is unknown or unbounded.
	retention *meteringv1.ClusterRetention
}

func (c *ComputeUsageSource) cluster(ctx context.Context, clusterID string, wanted map[string]bool, seconds int64, end time.Time) clusterResult {
	ctx, cancel := context.WithTimeout(ctx, clusterQueryTimeout)
	defer cancel()
	retention := c.retention(ctx, clusterID)
	fail := func(reason string, err error) clusterResult {
		c.logger.WarnContext(ctx, "workloadobs: compute usage unavailable for cluster", "cluster", clusterID, "reason", reason, "error", err)
		return clusterResult{failure: &meteringv1.PartialFailure{ClusterId: clusterID, Reason: reason}, retention: retention}
	}

	heartbeat, err := c.vectors.QueryVector(ctx, clusterID, fmt.Sprintf("sum(sum_over_time(%s[%ds]))", heartbeatRule, seconds), end)
	if err != nil {
		return fail("prometheus unavailable", err)
	}
	expected := float64(time.Duration(seconds) * time.Second / RuleEvaluationInterval)
	if len(heartbeat) == 0 || heartbeat[0].Value < minHeartbeatCoverage*expected {
		return fail("usage rules did not run for enough of the period", nil)
	}

	var values []*meteringv1.IntervalValue
	for _, m := range computeMeters {
		if !wanted[m.meter] {
			continue
		}
		q := fmt.Sprintf("sum by (project_id, service) (sum_over_time(%s[%ds])) * %d", m.rule, seconds, int64(RuleEvaluationInterval/time.Second))
		samples, err := c.vectors.QueryVector(ctx, clusterID, q, end)
		if err != nil {
			return fail("prometheus unavailable", err)
		}
		sort.Slice(samples, func(i, j int) bool {
			a, b := samples[i].Labels, samples[j].Labels
			if a["project_id"] != b["project_id"] {
				return a["project_id"] < b["project_id"]
			}
			return a["service"] < b["service"]
		})
		for _, s := range samples {
			values = append(values, &meteringv1.IntervalValue{
				ProjectId: s.Labels["project_id"], ClusterId: clusterID, Service: s.Labels["service"],
				Meter: m.meter, Quantity: s.Value, Unit: m.unit,
			})
		}
	}
	return clusterResult{values: values, retention: retention}
}

// retention looks up the cluster's Prometheus retention. It is advisory (it
// only feeds Metering's warning), so a failed lookup is logged and left out
// rather than failing the usage answer.
func (c *ComputeUsageSource) retention(ctx context.Context, clusterID string) *meteringv1.ClusterRetention {
	seconds, ok, err := c.vectors.RetentionSeconds(ctx, clusterID)
	if err != nil {
		c.logger.WarnContext(ctx, "workloadobs: prometheus retention unavailable for cluster", "cluster", clusterID, "error", err)
		return nil
	}
	if !ok {
		return nil
	}
	return &meteringv1.ClusterRetention{ClusterId: clusterID, RetentionSeconds: seconds}
}
