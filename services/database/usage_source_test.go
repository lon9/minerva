package database_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/database"
)

const gib = int64(1) << 30

func meteredDatabase(name, project string, storageGB int32, suspended bool) *paasv1beta1.Database {
	db := &paasv1beta1.Database{
		Name: name, Namespace: "env-e1", Labels: map[string]string{paasv1beta1.LabelProjectID: project}}
	db.Spec.StorageGB = storageGB
	db.Spec.Suspended = suspended
	return db
}

func meteredClient(t *testing.T, dbs ...*paasv1beta1.Database) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	objs := make([]client.Object, len(dbs))
	for i, db := range dbs {
		objs[i] = db
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func TestMeteringUsageSource_declaresTheDatabaseStorageSnapshotMeter(t *testing.T) {
	// Arrange
	src := database.NewMeteringUsageSource(fakeClusters{}, time.Now)

	// Act
	meters := src.SupportedMeters()

	// Assert
	require.Len(t, meters, 1)
	require.Equal(t, "database_storage", meters[0].GetMeter())
	require.Equal(t, meteringv1.MeterKind_METER_KIND_SNAPSHOT, meters[0].GetKind())
}

func TestMeteringUsageSource_Snapshot_sumsProvisionedStoragePerProjectIncludingSuspendedDatabases(t *testing.T) {
	// Arrange: a suspended Database has no Pod but its PVC remains, so it still counts.
	c1 := meteredClient(t,
		meteredDatabase("a", "p1", 10, false),
		meteredDatabase("b", "p1", 5, true),
		meteredDatabase("c", "p2", 1, false))
	c2 := meteredClient(t, meteredDatabase("d", "p1", 20, false))
	now := time.Date(2026, 10, 22, 10, 3, 0, 0, time.UTC)
	src := database.NewMeteringUsageSource(fakeClusters{clients: map[string]client.Client{"c1": c1, "c2": c2}}, func() time.Time { return now })

	// Act
	resp, err := src.Snapshot(context.Background(), []string{"database_storage"}, 0, "")

	// Assert
	require.NoError(t, err)
	got := map[string]float64{}
	for _, v := range resp.GetValues() {
		require.Equal(t, "database_storage", v.GetMeter())
		require.Equal(t, "bytes", v.GetUnit())
		got[v.GetProjectId()] = v.GetValue()
	}
	require.Equal(t, map[string]float64{"p1": float64(35 * gib), "p2": float64(gib)}, got)
	require.True(t, now.Equal(resp.GetMeasureTime().AsTime()))
}

func TestMeteringUsageSource_Snapshot_ignoresDatabasesWithoutAProject(t *testing.T) {
	// Arrange
	orphan := meteredDatabase("x", "", 10, false)
	orphan.Labels = nil
	src := database.NewMeteringUsageSource(fakeClusters{clients: map[string]client.Client{"c1": meteredClient(t, orphan)}}, time.Now)

	// Act
	resp, err := src.Snapshot(context.Background(), []string{"database_storage"}, 0, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, resp.GetValues())
}

func TestMeteringUsageSource_Snapshot_skipsAnUnreadableClusterAndKeepsTheRest(t *testing.T) {
	// Arrange: a Project lives on one cluster for its whole life (ADR-0097), so an
	// unreadable cluster leaves its Projects absent from this tick, never summed
	// short. The hourly roll-up averages the measurements it did see and marks the
	// hour incomplete when too few were seen, so the gap is not billed as zero.
	src := database.NewMeteringUsageSource(fakeClusters{
		clients:     map[string]client.Client{"ok": meteredClient(t, meteredDatabase("a", "p1", 10, false)), "down": nil},
		unreachable: map[string]bool{"down": true},
	}, time.Now)

	// Act
	resp, err := src.Snapshot(context.Background(), []string{"database_storage"}, 0, "")

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetValues(), 1)
	require.Equal(t, "p1", resp.GetValues()[0].GetProjectId())
	require.Equal(t, float64(10*gib), resp.GetValues()[0].GetValue())
}

func TestMeteringUsageSource_Snapshot_failsWhenNoClusterCanBeRead(t *testing.T) {
	// Arrange: with every cluster down the answer would be an empty snapshot that
	// looks like "no Databases anywhere", so the call fails instead.
	src := database.NewMeteringUsageSource(fakeClusters{
		clients:     map[string]client.Client{"a": nil, "b": nil},
		unreachable: map[string]bool{"a": true, "b": true},
	}, time.Now)

	// Act
	_, err := src.Snapshot(context.Background(), []string{"database_storage"}, 0, "")

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

func TestMeteringUsageSource_Interval_isNotSupported(t *testing.T) {
	// Arrange
	src := database.NewMeteringUsageSource(fakeClusters{}, time.Now)

	// Act
	_, err := src.Interval(context.Background(), []string{"database_storage"}, time.Now(), time.Now().Add(time.Hour), 0, "")

	// Assert
	require.Error(t, err)
}
