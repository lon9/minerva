package databasetombstone_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/databasetombstone"
)

var deletedAt = time.Date(2026, 10, 18, 9, 0, 0, 0, time.UTC)

func backedUpDatabase() *paasv1beta1.Database {
	earliest := metav1.NewTime(deletedAt.Add(-5 * 24 * time.Hour))
	db := &paasv1beta1.Database{
		Name:      "db-0001",
		Namespace: "env-1",
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     "proj-1",
			paasv1beta1.LabelEnvironmentID: "env-uuid-1",
		},
		Spec: paasv1beta1.DatabaseSpec{Version: "17", StorageGB: 20},
	}
	db.Status.EarliestRecoveryPoint = &earliest
	return db
}

func TestNew_recordsWhatARestoreNeedsFromTheDeletedDatabase(t *testing.T) {
	// Arrange
	db := backedUpDatabase()

	// Act
	cm, ok := databasetombstone.New(db, deletedAt)

	// Assert
	require.True(t, ok)
	require.Equal(t, "env-1", cm.Namespace)
	require.Equal(t, databasetombstone.Name("db-0001"), cm.Name)
	require.Equal(t, "proj-1", cm.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "db-0001", cm.Labels[paasv1beta1.LabelDatabaseID])
	require.Equal(t, "true", cm.Labels[databasetombstone.Label])

	got, err := databasetombstone.Parse(cm)
	require.NoError(t, err)
	require.Equal(t, databasetombstone.Info{
		DatabaseID:            "db-0001",
		ProjectID:             "proj-1",
		Version:               "17",
		StorageGB:             20,
		EarliestRecoveryPoint: db.Status.EarliestRecoveryPoint.Time,
		DeletedAt:             deletedAt,
	}, got)
}

func TestNew_aDatabaseThatNeverBackedUpLeavesNothingToRestore(t *testing.T) {
	// Arrange
	db := backedUpDatabase()
	db.Status.EarliestRecoveryPoint = nil

	// Act
	_, ok := databasetombstone.New(db, deletedAt)

	// Assert
	require.False(t, ok)
}

func TestParse_rejectsAConfigMapThatIsNotAWholeTombstone(t *testing.T) {
	// Arrange
	cm, _ := databasetombstone.New(backedUpDatabase(), deletedAt)
	delete(cm.Data, "storageGB")

	// Act
	_, err := databasetombstone.Parse(cm)

	// Assert
	require.Error(t, err)
}

func TestExpired_endsTheGracePeriodSevenDaysAfterTheDelete(t *testing.T) {
	info := databasetombstone.Info{DeletedAt: deletedAt}
	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"just deleted", deletedAt, false},
		{"one second before the week is out", deletedAt.Add(databasetombstone.Retention - time.Second), false},
		{"the week is out", deletedAt.Add(databasetombstone.Retention), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, info.Expired(tc.now))
		})
	}
}
