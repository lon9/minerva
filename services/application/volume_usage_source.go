package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/lon9/minerva/pkg/connecterr"

	"connectrpc.com/connect/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/pkg/usagesource"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
)

// VolumeStorageMeter is the Metering meter for provisioned Volume storage (ADR-0176).
const VolumeStorageMeter = "volume_storage"

// volumeBytesPerGB is the size of one sizeGB unit: the PVC asks for "<n>Gi".
const volumeBytesPerGB = int64(1) << 30

// volumeClusterReadTimeout bounds the Volume list of one workload cluster.
const volumeClusterReadTimeout = 30 * time.Second

// VolumeUsageClusters is the set of workload clusters a Volume may live on
// (*kubeclient.Registry).
type VolumeUsageClusters interface {
	ClusterIDs() []string
	Client(clusterID string) (client.Client, error)
}

// VolumeUsageSource implements usagesource.Backend for "volume_storage": the
// provisioned size of each Project's Volumes. It is provisioned size, not the
// bytes written: a stopped Application has no Pod but its Volume stays, so it
// counts (ADR-0176, ADR-0086).
type VolumeUsageSource struct {
	clusters VolumeUsageClusters
	now      func() time.Time
}

var _ usagesource.Backend = (*VolumeUsageSource)(nil)

// NewVolumeUsageSource returns a VolumeUsageSource over clusters. A nil now uses time.Now.
func NewVolumeUsageSource(clusters VolumeUsageClusters, now func() time.Time) *VolumeUsageSource {
	if now == nil {
		now = time.Now
	}
	return &VolumeUsageSource{clusters: clusters, now: now}
}

// SupportedMeters declares the snapshot meter "volume_storage".
func (u *VolumeUsageSource) SupportedMeters() []*meteringv1.SupportedMeter {
	return []*meteringv1.SupportedMeter{{Meter: VolumeStorageMeter, Kind: meteringv1.MeterKind_METER_KIND_SNAPSHOT}}
}

// Interval is never called: Volume declares no interval meter.
func (u *VolumeUsageSource) Interval(context.Context, []string, time.Time, time.Time, int, string) (*meteringv1.GetIntervalUsageResponse, error) {
	return nil, fmt.Errorf("application: no interval meters")
}

// Snapshot reads the Volume CRDs of every workload cluster now; listing
// Volumes is cheap, so unlike the scanning sources it needs no cached scan.
// A cluster that cannot be read is skipped with a warning: a Project's Volumes
// all live on its one cluster (ADR-0097), so its Projects are absent from this
// tick rather than summed short, and the hourly roll-up averages the
// measurements it saw and marks the hour incomplete when too few were. Only when
// no cluster can be read does the call fail, because the answer would otherwise
// be an empty snapshot indistinguishable from "no Volumes anywhere".
func (u *VolumeUsageSource) Snapshot(ctx context.Context, _ []string, pageSize int, pageToken string) (*meteringv1.GetSnapshotResponse, error) {
	ids := u.clusters.ClusterIDs()
	perCluster := make(map[string]map[string]int64, len(ids))
	var mu sync.Mutex
	results := usagesource.ForEachCluster(ctx, ids, volumeClusterReadTimeout, 0, func(ctx context.Context, clusterID string) error {
		got := map[string]int64{}
		if err := u.addCluster(ctx, clusterID, got); err != nil {
			return err
		}
		mu.Lock()
		perCluster[clusterID] = got
		mu.Unlock()
		return nil
	})
	bytes := map[string]int64{}
	var failed []error
	for _, r := range results {
		if r.Err != nil {
			slog.WarnContext(ctx, "volume storage snapshot: workload cluster unreadable, its Projects are absent from this tick", "cluster", r.ClusterID, "error", r.Err)
			failed = append(failed, fmt.Errorf("cluster %s: %w", r.ClusterID, r.Err))
			continue
		}
		for projectID, b := range perCluster[r.ClusterID] {
			bytes[projectID] += b
		}
	}
	if len(failed) > 0 && len(failed) == len(results) {
		return nil, connecterr.Cause(connect.CodeUnavailable, fmt.Errorf("application: no workload cluster readable: %w", errors.Join(failed...)))
	}
	return usagesource.SnapshotPage(VolumeStorageMeter, "bytes", bytes, u.now(), pageSize, pageToken)
}

func (u *VolumeUsageSource) addCluster(ctx context.Context, clusterID string, bytes map[string]int64) error {
	c, err := u.clusters.Client(clusterID)
	if err != nil {
		return err
	}
	var vols paasv1beta1.VolumeList
	err = kubeclient.EachPage(ctx, c, &vols, kubeclient.DefaultPageSize, func() error {
		for i := range vols.Items {
			vol := &vols.Items[i]
			if projectID := vol.Labels[paasv1beta1.LabelProjectID]; projectID != "" {
				bytes[projectID] += int64(vol.Spec.SizeGB) * volumeBytesPerGB
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("list volumes: %w", err)
	}
	return nil
}
