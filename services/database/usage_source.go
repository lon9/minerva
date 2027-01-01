package database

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

// DatabaseStorageMeter is the Metering meter for provisioned Database storage
// (ADR-0123).
const DatabaseStorageMeter = "database_storage"

// bytesPerGB is the size of one storageGB unit: the Cluster asks CNPG for
// "<n>Gi", so a Database's volume is n * 2^30 bytes.
const bytesPerGB = int64(1) << 30

// clusterReadTimeout bounds the Database list of one workload cluster.
const clusterReadTimeout = 30 * time.Second

// ClusterClients is the set of workload clusters a Database may live on
// (*kubeclient.Registry).
type ClusterClients interface {
	ClusterIDs() []string
	Client(clusterID string) (client.Client, error)
}

// MeteringUsageSource implements usagesource.Backend for "database_storage": the
// provisioned storage of each Project's Databases. It is provisioned size, not
// the bytes Postgres wrote (ADR-0123 design 10章): a suspended Database has no
// Pod but its volume stays, so it counts.
type MeteringUsageSource struct {
	clusters ClusterClients
	now      func() time.Time
}

var _ usagesource.Backend = (*MeteringUsageSource)(nil)

// NewMeteringUsageSource returns a MeteringUsageSource over clusters. A nil now uses time.Now.
func NewMeteringUsageSource(clusters ClusterClients, now func() time.Time) *MeteringUsageSource {
	if now == nil {
		now = time.Now
	}
	return &MeteringUsageSource{clusters: clusters, now: now}
}

// SupportedMeters declares the snapshot meter "database_storage".
func (u *MeteringUsageSource) SupportedMeters() []*meteringv1.SupportedMeter {
	return []*meteringv1.SupportedMeter{{Meter: DatabaseStorageMeter, Kind: meteringv1.MeterKind_METER_KIND_SNAPSHOT}}
}

// Interval is never called: Database declares no interval meter.
func (u *MeteringUsageSource) Interval(context.Context, []string, time.Time, time.Time, int, string) (*meteringv1.GetIntervalUsageResponse, error) {
	return nil, fmt.Errorf("database: no interval meters")
}

// Snapshot reads the Database CRDs of every workload cluster now; listing
// Databases is cheap, so unlike the scanning sources it needs no cached scan.
// A cluster that cannot be read is skipped with a warning: a Project's Databases
// all live on its one cluster (ADR-0097), so its Projects are absent from this
// tick rather than summed short, and the hourly roll-up averages the
// measurements it saw and marks the hour incomplete when too few were. Only when
// no cluster can be read does the call fail, because the answer would otherwise
// be an empty snapshot indistinguishable from "no Databases anywhere".
func (u *MeteringUsageSource) Snapshot(ctx context.Context, _ []string, pageSize int, pageToken string) (*meteringv1.GetSnapshotResponse, error) {
	ids := u.clusters.ClusterIDs()
	perCluster := make(map[string]map[string]int64, len(ids))
	var mu sync.Mutex
	results := usagesource.ForEachCluster(ctx, ids, clusterReadTimeout, 0, func(ctx context.Context, clusterID string) error {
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
			slog.WarnContext(ctx, "database storage snapshot: workload cluster unreadable, its Projects are absent from this tick", "cluster", r.ClusterID, "error", r.Err)
			failed = append(failed, fmt.Errorf("cluster %s: %w", r.ClusterID, r.Err))
			continue
		}
		for projectID, b := range perCluster[r.ClusterID] {
			bytes[projectID] += b
		}
	}
	if len(failed) > 0 && len(failed) == len(results) {
		return nil, connecterr.Cause(connect.CodeUnavailable, fmt.Errorf("database: no workload cluster readable: %w", errors.Join(failed...)))
	}
	return usagesource.SnapshotPage(DatabaseStorageMeter, "bytes", bytes, u.now(), pageSize, pageToken)
}

func (u *MeteringUsageSource) addCluster(ctx context.Context, clusterID string, bytes map[string]int64) error {
	c, err := u.clusters.Client(clusterID)
	if err != nil {
		return err
	}
	var dbs paasv1beta1.DatabaseList
	err = kubeclient.EachPage(ctx, c, &dbs, kubeclient.DefaultPageSize, func() error {
		for i := range dbs.Items {
			db := &dbs.Items[i]
			if projectID := db.Labels[paasv1beta1.LabelProjectID]; projectID != "" {
				bytes[projectID] += int64(db.Spec.StorageGB) * bytesPerGB
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("list databases: %w", err)
	}
	return nil
}
