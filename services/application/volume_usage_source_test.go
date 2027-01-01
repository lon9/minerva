package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/application"
)

const usageGiB = float64(int64(1) << 30)

type usageClusters struct {
	clients     map[string]client.Client
	unreachable map[string]bool
}

func (f usageClusters) ClusterIDs() []string {
	ids := make([]string, 0, len(f.clients))
	for id := range f.clients {
		ids = append(ids, id)
	}
	return ids
}

func (f usageClusters) Client(id string) (client.Client, error) {
	if f.unreachable[id] {
		return nil, errors.New("cluster " + id + " unreachable")
	}
	return f.clients[id], nil
}

func meteredVolume(name, project string, sizeGB int32) *paasv1beta1.Volume {
	v := &paasv1beta1.Volume{Name: name, Namespace: "env-e1", Labels: map[string]string{paasv1beta1.LabelProjectID: project}}
	v.Spec.SizeGB = sizeGB
	return v
}

func usageClient(t *testing.T, vols ...*paasv1beta1.Volume) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	objs := make([]client.Object, len(vols))
	for i, v := range vols {
		objs[i] = v
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func TestVolumeUsageSource_declaresTheVolumeStorageSnapshotMeter(t *testing.T) {
	// Arrange
	src := application.NewVolumeUsageSource(usageClusters{}, time.Now)

	// Act
	meters := src.SupportedMeters()

	// Assert
	require.Len(t, meters, 1)
	require.Equal(t, "volume_storage", meters[0].GetMeter())
	require.Equal(t, meteringv1.MeterKind_METER_KIND_SNAPSHOT, meters[0].GetKind())
}

func TestVolumeUsageSource_Snapshot_sumsProvisionedSizePerProjectAcrossClusters(t *testing.T) {
	// Arrange
	c1 := usageClient(t, meteredVolume("a", "p1", 10), meteredVolume("b", "p1", 5), meteredVolume("c", "p2", 1))
	c2 := usageClient(t, meteredVolume("d", "p1", 3))
	now := time.Date(2026, 12, 19, 10, 3, 0, 0, time.UTC)
	src := application.NewVolumeUsageSource(usageClusters{clients: map[string]client.Client{"c1": c1, "c2": c2}}, func() time.Time { return now })

	// Act
	resp, err := src.Snapshot(context.Background(), []string{"volume_storage"}, 0, "")

	// Assert
	require.NoError(t, err)
	got := map[string]float64{}
	for _, v := range resp.GetValues() {
		require.Equal(t, "volume_storage", v.GetMeter())
		require.Equal(t, "bytes", v.GetUnit())
		got[v.GetProjectId()] = v.GetValue()
	}
	require.Equal(t, map[string]float64{"p1": 18 * usageGiB, "p2": usageGiB}, got)
	require.True(t, now.Equal(resp.GetMeasureTime().AsTime()))
}

func TestVolumeUsageSource_Snapshot_ignoresVolumesWithoutAProject(t *testing.T) {
	// Arrange
	c := usageClient(t, meteredVolume("x", "", 10), meteredVolume("y", "p1", 2))
	src := application.NewVolumeUsageSource(usageClusters{clients: map[string]client.Client{"c1": c}}, time.Now)

	// Act
	resp, err := src.Snapshot(context.Background(), nil, 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetValues(), 1)
	require.Equal(t, "p1", resp.GetValues()[0].GetProjectId())
}

func TestVolumeUsageSource_Snapshot_skipsAnUnreadableClusterButFailsWhenNoneIsReadable(t *testing.T) {
	// Arrange
	good := usageClient(t, meteredVolume("a", "p1", 4))
	partial := application.NewVolumeUsageSource(usageClusters{
		clients: map[string]client.Client{"c1": good, "c2": nil}, unreachable: map[string]bool{"c2": true}}, time.Now)
	none := application.NewVolumeUsageSource(usageClusters{
		clients: map[string]client.Client{"c2": nil}, unreachable: map[string]bool{"c2": true}}, time.Now)

	// Act
	resp, partialErr := partial.Snapshot(context.Background(), nil, 0, "")
	_, noneErr := none.Snapshot(context.Background(), nil, 0, "")

	// Assert
	require.NoError(t, partialErr)
	require.Len(t, resp.GetValues(), 1)
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(noneErr))
}
