package build

import (
	"context"
	"fmt"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/usagesource"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

const (
	// BuildMeter is the Metering meter for Build run time (ADR-0123).
	BuildMeter = "build"
	// buildUnit is the unit of BuildMeter.
	buildUnit = "seconds"
	// clusterReadTimeout bounds the Build list of one workload cluster.
	clusterReadTimeout = 30 * time.Second
)

// ClusterClients is the set of workload clusters a Build may live on
// (*kubeclient.Registry).
type ClusterClients interface {
	ClusterIDs() []string
	Client(clusterID string) (client.Client, error)
}

// UsageSource implements usagesource.Backend for the "build" meter: how many
// seconds each Project's Builds ran inside a period. It reads the Build CRDs of
// every workload cluster, so the answer for a closed period does not depend on
// when it is asked (until a finished Build is garbage-collected, build_ttl.go).
type UsageSource struct {
	clusters ClusterClients
	now      func() time.Time
}

var _ usagesource.Backend = (*UsageSource)(nil)

// NewUsageSource returns a UsageSource over clusters. A nil now uses time.Now.
func NewUsageSource(clusters ClusterClients, now func() time.Time) *UsageSource {
	if now == nil {
		now = time.Now
	}
	return &UsageSource{clusters: clusters, now: now}
}

// SupportedMeters declares the interval meter "build".
func (u *UsageSource) SupportedMeters() []*meteringv1.SupportedMeter {
	return []*meteringv1.SupportedMeter{{Meter: BuildMeter, Kind: meteringv1.MeterKind_METER_KIND_INTERVAL}}
}

// Snapshot is never called: Build declares no snapshot meter.
func (u *UsageSource) Snapshot(context.Context, []string, int, string) (*meteringv1.GetSnapshotResponse, error) {
	return nil, fmt.Errorf("build: no snapshot meters")
}

// Interval sums, per Project, the seconds of [start, end) that Builds ran. A
// Build with no recorded start (existing_image, or failed before a Pod) ran for
// zero seconds, as in reportBuildSeconds. A Build that has not finished runs
// until the period end, but never past now, so asking for a period that has
// not ended yet does not count the future. A cluster that cannot be read is
// reported as a partial failure rather than failing the whole call.
func (u *UsageSource) Interval(ctx context.Context, _ []string, start, end time.Time, _ int, _ string) (*meteringv1.GetIntervalUsageResponse, error) {
	if now := u.now(); end.After(now) {
		end = now
	}
	ids := u.clusters.ClusterIDs()
	perCluster := make(map[string]map[string]float64, len(ids))
	var mu sync.Mutex
	results := usagesource.ForEachCluster(ctx, ids, clusterReadTimeout, 0, func(ctx context.Context, clusterID string) error {
		got := map[string]float64{}
		if err := u.addCluster(ctx, clusterID, start, end, got); err != nil {
			return err
		}
		mu.Lock()
		perCluster[clusterID] = got
		mu.Unlock()
		return nil
	})
	seconds := map[string]float64{}
	var failures []*meteringv1.PartialFailure
	for _, r := range results {
		if r.Err != nil {
			failures = append(failures, &meteringv1.PartialFailure{ClusterId: r.ClusterID, Reason: r.Err.Error()})
			continue
		}
		for projectID, s := range perCluster[r.ClusterID] {
			seconds[projectID] += s
		}
	}
	values := make([]*meteringv1.IntervalValue, 0, len(seconds))
	for projectID, s := range seconds {
		values = append(values, &meteringv1.IntervalValue{
			ProjectId: projectID, Service: BuildMeter, Meter: BuildMeter, Quantity: s, Unit: buildUnit,
		})
	}
	return &meteringv1.GetIntervalUsageResponse{Values: values, PartialFailures: failures}, nil
}

// addCluster adds the overlap of every Build on clusterID with [start, end) to seconds.
func (u *UsageSource) addCluster(ctx context.Context, clusterID string, start, end time.Time, seconds map[string]float64) error {
	c, err := u.clusters.Client(clusterID)
	if err != nil {
		return fmt.Errorf("client: %w", err)
	}
	var builds paasv1beta1.BuildList
	err = kubeclient.EachPage(ctx, c, &builds, kubeclient.DefaultPageSize, func() error {
		for i := range builds.Items {
			b := &builds.Items[i]
			projectID := b.Labels[paasv1beta1.LabelProjectID]
			if b.Status.StartTime == nil || projectID == "" {
				continue
			}
			ran := b.Status.StartTime.Time
			finished := end
			if b.Status.CompletionTime != nil {
				finished = b.Status.CompletionTime.Time
			}
			if ran.Before(start) {
				ran = start
			}
			if finished.After(end) {
				finished = end
			}
			if !finished.After(ran) {
				continue
			}
			seconds[projectID] += finished.Sub(ran).Seconds()
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("list builds: %w", err)
	}
	return nil
}
