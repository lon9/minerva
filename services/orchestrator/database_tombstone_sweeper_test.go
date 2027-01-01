package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/databasetombstone"
)

// tombstoneDeletedAgo is the tombstone of a Database named name, deleted ago before backupClock.
func tombstoneDeletedAgo(t *testing.T, name string, ago time.Duration) *corev1.ConfigMap {
	t.Helper()
	earliest := metav1.NewTime(backupClock.Add(-10 * 24 * time.Hour))
	db := testDatabase(func(d *paasv1beta1.Database) {
		d.Name = name
		d.Status.EarliestRecoveryPoint = &earliest
	})
	cm, ok := databasetombstone.New(db, backupClock.Add(-ago))
	require.True(t, ok)
	return cm
}

func sweepWith(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
	sweeper := &DatabaseTombstoneSweeper{Client: c, Reader: c, Now: func() time.Time { return backupClock }}
	require.NoError(t, sweeper.Sweep(context.Background()))
	return c
}

func tombstoneExists(t *testing.T, c client.Client, name string) bool {
	t.Helper()
	err := c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: databasetombstone.Name(name)}, &corev1.ConfigMap{})
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestDatabaseTombstoneSweeper_removesTombstonesPastTheGracePeriodAndKeepsTheRest(t *testing.T) {
	// Arrange
	c := sweepWith(t,
		tombstoneDeletedAgo(t, "db-old", databasetombstone.Retention),
		tombstoneDeletedAgo(t, "db-recent", databasetombstone.Retention-time.Hour),
	)

	// Assert
	require.False(t, tombstoneExists(t, c, "db-old"))
	require.True(t, tombstoneExists(t, c, "db-recent"))
}

func TestDatabaseTombstoneSweeper_removesADamagedTombstoneRatherThanKeepingItForever(t *testing.T) {
	// Arrange
	damaged := tombstoneDeletedAgo(t, "db-damaged", time.Hour)
	delete(damaged.Data, "deletedAt")

	// Act
	c := sweepWith(t, damaged)

	// Assert
	require.False(t, tombstoneExists(t, c, "db-damaged"))
}

func TestDatabaseTombstoneSweeper_leavesOtherConfigMapsAlone(t *testing.T) {
	// Arrange
	other := &corev1.ConfigMap{Name: "app-config", Namespace: dbNamespace, Data: map[string]string{"deletedAt": "2000-01-01T00:00:00Z"}}

	// Act
	c := sweepWith(t, other)

	// Assert
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(other), &corev1.ConfigMap{}))
}
