package database_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/databasetombstone"
	"github.com/lon9/minerva/services/database"
)

var backupNow = time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

// cnpgBackup is a CloudNativePG Backup of the Database cluster, in the given phase.
func cnpgBackup(name, cluster, phase string, mutate ...func(*unstructured.Unstructured)) *unstructured.Unstructured {
	b := &unstructured.Unstructured{Object: map[string]any{
		"spec":   map[string]any{"cluster": map[string]any{"name": cluster}, "method": "plugin"},
		"status": map[string]any{"phase": phase},
	}}
	b.SetGroupVersionKind(database.BackupGVK)
	b.SetName(name)
	b.SetNamespace(testNS)
	for _, m := range mutate {
		m(b)
	}
	return b
}

// cnpgCluster is the CloudNativePG Cluster of Database n; withPlugin says whether the Orchestrator
// declared the Barman Cloud plugin on it (it does only where backups are configured).
func cnpgCluster(n int, withPlugin bool) *unstructured.Unstructured {
	spec := map[string]any{"instances": int64(1)}
	if withPlugin {
		spec["plugins"] = []any{map[string]any{"name": "barman-cloud.cloudnative-pg.io", "isWALArchiver": true}}
	}
	c := &unstructured.Unstructured{Object: map[string]any{"spec": spec}}
	c.SetGroupVersionKind(database.ClusterGVK)
	c.SetName(dbID(n))
	c.SetNamespace(testNS)
	return c
}

func backupTimes(started, stopped string) func(*unstructured.Unstructured) {
	return func(b *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(b.Object, started, "status", "startedAt")
		if stopped != "" {
			_ = unstructured.SetNestedField(b.Object, stopped, "status", "stoppedAt")
		}
	}
}

func listBackups(t *testing.T, c client.Client) []unstructured.Unstructured {
	t.Helper()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(database.BackupGVK)
	require.NoError(t, c.List(context.Background(), &list))
	return list.Items
}

func TestListBackups_returnsOnlyThisDatabasesBackupsInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), existingDatabase(2, "other-db"),
		cnpgBackup("b-02", dbID(1), "completed", backupTimes("2026-10-16T03:00:00Z", "2026-10-16T03:01:00Z")),
		cnpgBackup("b-01", dbID(1), "completed"),
		cnpgBackup("b-99", dbID(2), "completed"))

	// Act
	got, next, err := newService(t, c).ListBackups(context.Background(), testProject, testEnvID, dbID(1), 0, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, next)
	require.Len(t, got, 2)
	require.Equal(t, "b-01", got[0].Name)
	require.Equal(t, "b-02", got[1].Name)
	require.Equal(t, time.Date(2026, 10, 16, 3, 0, 0, 0, time.UTC), got[1].StartTime.UTC())
	require.Equal(t, time.Date(2026, 10, 16, 3, 1, 0, 0, time.UTC), got[1].StopTime.UTC())
}

func TestListBackups_mapsTheOperatorsPhasesOntoFour(t *testing.T) {
	cases := map[string]database.BackupPhase{
		"":                   database.BackupPending,
		"pending":            database.BackupPending,
		"started":            database.BackupRunning,
		"running":            database.BackupRunning,
		"finalizing":         database.BackupRunning,
		"completed":          database.BackupCompleted,
		"failed":             database.BackupFailed,
		"walArchivingFailed": database.BackupFailed,
	}
	for phase, want := range cases {
		t.Run("phase "+phase, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), cnpgBackup("b-01", dbID(1), phase))

			// Act
			got, _, err := newService(t, c).ListBackups(context.Background(), testProject, testEnvID, dbID(1), 0, "")

			// Assert
			require.NoError(t, err)
			require.Equal(t, want, got[0].Phase)
		})
	}
}

func TestListBackups_reportsWhyAFailedBackupFailed(t *testing.T) {
	// Arrange
	failed := cnpgBackup("b-01", dbID(1), "failed", func(b *unstructured.Unstructured) {
		_ = unstructured.SetNestedField(b.Object, "bucket not reachable", "status", "error")
	})
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), failed)

	// Act
	got, _, err := newService(t, c).ListBackups(context.Background(), testProject, testEnvID, dbID(1), 0, "")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "bucket not reachable", got[0].Error)
}

func TestListBackups_tellsManualBackupsFromScheduledOnes(t *testing.T) {
	// Arrange
	manual := cnpgBackup("b-01", dbID(1), "completed", func(b *unstructured.Unstructured) {
		b.SetLabels(map[string]string{database.LabelBackupTrigger: "manual"})
	})
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), manual, cnpgBackup("b-02", dbID(1), "completed"))

	// Act
	got, _, err := newService(t, c).ListBackups(context.Background(), testProject, testEnvID, dbID(1), 0, "")

	// Assert
	require.NoError(t, err)
	require.True(t, got[0].Manual)
	require.False(t, got[1].Manual)
}

func TestListBackups_pagesByName(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"),
		cnpgBackup("b-01", dbID(1), "completed"), cnpgBackup("b-02", dbID(1), "completed"), cnpgBackup("b-03", dbID(1), "completed"))
	svc := newService(t, c)

	// Act
	first, token, err := svc.ListBackups(context.Background(), testProject, testEnvID, dbID(1), 2, "")
	require.NoError(t, err)
	second, last, err := svc.ListBackups(context.Background(), testProject, testEnvID, dbID(1), 2, token)

	// Assert
	require.NoError(t, err)
	require.Len(t, first, 2)
	require.NotEmpty(t, token)
	require.Len(t, second, 1)
	require.Equal(t, "b-03", second[0].Name)
	require.Empty(t, last)
}

func TestListBackups_aDatabaseOfAnotherProjectIsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, _, err := newService(t, c).ListBackups(context.Background(), "other-project", testEnvID, dbID(1), 0, "")

	// Assert
	require.ErrorIs(t, err, database.ErrDatabaseNotFound)
}

func TestTriggerBackup_createsAManualPluginBackupOfTheDatabaseCluster(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), cnpgCluster(1, true))
	svc := newService(t, c, database.WithClock(func() time.Time { return backupNow }))

	// Act
	got, err := svc.TriggerBackup(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, dbID(1)+"-manual-20261017120000", got.Name)
	require.True(t, got.Manual)
	require.Equal(t, database.BackupPending, got.Phase)
	stored := listBackups(t, c)
	require.Len(t, stored, 1)
	cluster, _, _ := unstructured.NestedString(stored[0].Object, "spec", "cluster", "name")
	method, _, _ := unstructured.NestedString(stored[0].Object, "spec", "method")
	plugin, _, _ := unstructured.NestedString(stored[0].Object, "spec", "pluginConfiguration", "name")
	require.Equal(t, dbID(1), cluster)
	require.Equal(t, "plugin", method)
	require.Equal(t, "barman-cloud.cloudnative-pg.io", plugin)
	require.Equal(t, "manual", stored[0].GetLabels()[database.LabelBackupTrigger])
	require.Equal(t, testProject, stored[0].GetLabels()[paasv1beta1.LabelProjectID])
	require.Equal(t, dbID(1), stored[0].GetLabels()[paasv1beta1.LabelDatabaseID])
}

func TestTriggerBackup_refusesWhileABackupOfTheDatabaseIsStillRunning(t *testing.T) {
	for _, phase := range []string{"", "pending", "started", "running", "finalizing"} {
		t.Run("phase "+phase, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), cnpgBackup("b-01", dbID(1), phase))

			// Act
			_, err := newService(t, c).TriggerBackup(context.Background(), testProject, testEnvID, dbID(1))

			// Assert
			require.ErrorIs(t, err, database.ErrBackupInProgress)
			require.Len(t, listBackups(t, c), 1, "no second backup is started")
		})
	}
}

func TestTriggerBackup_finishedOrOtherDatabasesBackupsDoNotBlock(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"), existingDatabase(2, "other-db"), cnpgCluster(1, true),
		cnpgBackup("b-01", dbID(1), "completed"), cnpgBackup("b-02", dbID(1), "failed"), cnpgBackup("b-03", dbID(2), "running"))

	// Act
	_, err := newService(t, c).TriggerBackup(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
}

func TestTriggerBackup_refusesAStoppedOrDeletingDatabase(t *testing.T) {
	// Arrange
	stopped := existingDatabase(1, "stopped-db", func(d *paasv1beta1.Database) { d.Spec.Suspended = true })
	deleting := existingDatabase(2, "deleting-db", func(d *paasv1beta1.Database) {
		d.DeletionTimestamp = &metav1.Time{Time: backupNow}
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
	})
	c := newClient(t, readyEnvironment(testProject), stopped, deleting)
	svc := newService(t, c)

	// Act
	_, errStopped := svc.TriggerBackup(context.Background(), testProject, testEnvID, dbID(1))
	_, errDeleting := svc.TriggerBackup(context.Background(), testProject, testEnvID, dbID(2))

	// Assert
	require.ErrorIs(t, errStopped, database.ErrDatabaseStopped)
	require.ErrorIs(t, errDeleting, database.ErrDatabaseDeleting)
	require.Empty(t, listBackups(t, c))
}

func TestTriggerBackup_refusesWhenTheClusterHasNoBackupPlugin(t *testing.T) {
	cases := map[string][]client.Object{
		"cluster without the plugin": {cnpgCluster(1, false)},
		"cluster not created yet":    nil,
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := newClient(t, append([]client.Object{readyEnvironment(testProject), existingDatabase(1, "orders-db")}, extra...)...)

			// Act
			_, err := newService(t, c).TriggerBackup(context.Background(), testProject, testEnvID, dbID(1))

			// Assert
			require.ErrorIs(t, err, database.ErrBackupNotConfigured)
			require.Empty(t, listBackups(t, c), "no Backup that CNPG would only fail is created")
		})
	}
}

func TestTriggerBackup_aDatabaseOfAnotherProjectIsNotFound(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, err := newService(t, c).TriggerBackup(context.Background(), "other-project", testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrDatabaseNotFound)
	require.Empty(t, listBackups(t, c))
}

func TestListRestorePoints_returnsTheWindowTheOrchestratorPublished(t *testing.T) {
	// Arrange
	earliest, last := metav1.NewTime(backupNow.Add(-7*24*time.Hour)), metav1.NewTime(backupNow.Add(-2*time.Hour))
	db := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Status.EarliestRecoveryPoint, d.Status.LastSuccessfulBackup = &earliest, &last
	})
	c := newClient(t, readyEnvironment(testProject), db)

	// Act
	got, err := newService(t, c).ListRestorePoints(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, earliest.Time, got.EarliestRecoveryPoint.UTC())
	require.Equal(t, last.Time, got.LastSuccessfulBackup.UTC())
}

func TestListRestorePoints_hasNoWindowBeforeTheFirstBackup(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	got, err := newService(t, c).ListRestorePoints(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Nil(t, got.EarliestRecoveryPoint)
	require.Nil(t, got.LastSuccessfulBackup)
}

// restorableSource is a Database with a week of recovery points: version 17, 20 GB.
func restorableSource(n int, mutate ...func(*paasv1beta1.Database)) *paasv1beta1.Database {
	earliest := metav1.NewTime(backupNow.Add(-7 * 24 * time.Hour))
	return existingDatabase(n, "source-db", append([]func(*paasv1beta1.Database){func(d *paasv1beta1.Database) {
		d.Status.EarliestRecoveryPoint = &earliest
	}}, mutate...)...)
}

func restoreInput(mutate ...func(*database.CreateInput)) database.CreateInput {
	in := validCreate()
	in.Name = "restored-db"
	in.DisplayName = "restored-db"
	in.RestoreFrom = &database.RestoreInput{DatabaseID: dbID(9)}
	for _, m := range mutate {
		m(&in)
	}
	return in
}

func TestCreateDatabase_restoreFromRecordsTheSourceAndKeepsItsMajorVersion(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), restorableSource(9, func(d *paasv1beta1.Database) { d.Spec.Version = "16" }))
	svc := newService(t, c, database.WithClock(func() time.Time { return backupNow }))
	target := backupNow.Add(-3 * time.Hour)

	// Act
	db, err := svc.CreateDatabase(context.Background(), restoreInput(func(in *database.CreateInput) {
		in.RestoreFrom.TargetTime = &target
	}))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "16", db.Spec.Version, "a physical backup restores into the same major version, so the default follows the source")
	require.NotNil(t, db.Spec.RestoreFrom)
	require.Equal(t, dbID(9), db.Spec.RestoreFrom.DatabaseID)
	require.True(t, target.Equal(db.Spec.RestoreFrom.TargetTime.Time))
}

func TestCreateDatabase_restoreToTheLatestLeavesTheTargetTimeEmpty(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), restorableSource(9))

	// Act
	db, err := newService(t, c, database.WithClock(func() time.Time { return backupNow })).CreateDatabase(context.Background(), restoreInput())

	// Assert
	require.NoError(t, err)
	require.Nil(t, db.Spec.RestoreFrom.TargetTime)
}

func TestCreateDatabase_restoreIsRefusedWhenTheSourceCannotBeRestored(t *testing.T) {
	cases := []struct {
		name    string
		sources []*paasv1beta1.Database
		mutate  func(*database.CreateInput)
		want    error
	}{
		{"source does not exist", nil, nil, database.ErrInvalidArgument},
		{"source id is malformed", []*paasv1beta1.Database{restorableSource(9)}, func(in *database.CreateInput) { in.RestoreFrom.DatabaseID = "nope" }, database.ErrInvalidArgument},
		{"source belongs to another project", []*paasv1beta1.Database{restorableSource(9, func(d *paasv1beta1.Database) {
			d.Labels[paasv1beta1.LabelProjectID] = "other-project"
		})}, nil, database.ErrInvalidArgument},
		{"source has no backup yet", []*paasv1beta1.Database{existingDatabase(9, "source-db")}, nil, database.ErrNoRecoveryPoint},
		{"version differs from the source", []*paasv1beta1.Database{restorableSource(9)}, func(in *database.CreateInput) { in.Version = "18" }, database.ErrInvalidArgument},
		{"storage is smaller than the source", []*paasv1beta1.Database{restorableSource(9)}, func(in *database.CreateInput) { in.StorageGB = 10 }, database.ErrInvalidArgument},
		{"target is before the earliest recovery point", []*paasv1beta1.Database{restorableSource(9)}, func(in *database.CreateInput) {
			in.RestoreFrom.TargetTime = new(backupNow.Add(-8 * 24 * time.Hour))
		}, database.ErrInvalidArgument},
		{"target is in the future", []*paasv1beta1.Database{restorableSource(9)}, func(in *database.CreateInput) {
			in.RestoreFrom.TargetTime = new(backupNow.Add(time.Minute))
		}, database.ErrInvalidArgument},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			objs := []client.Object{readyEnvironment(testProject)}
			for _, src := range tc.sources {
				objs = append(objs, src)
			}
			c := newClient(t, objs...)
			quota := &fakeQuota{}
			svc := newService(t, c, database.WithClock(func() time.Time { return backupNow }), database.WithQuota(quota))
			in := restoreInput()
			if tc.mutate != nil {
				tc.mutate(&in)
			}

			// Act
			_, err := svc.CreateDatabase(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, tc.want)
			require.Len(t, listDatabases(t, c), len(tc.sources), "nothing is created")
			require.Empty(t, quota.deltas, "no capacity is reserved for a restore that cannot happen")
		})
	}
}

// tombstoneOf is the record a Database 9 leaves when it is deleted deletedAgo before backupNow,
// version 16 and 20 GB, with a week of recovery points behind it.
func tombstoneOf(deletedAgo time.Duration, mutate ...func(*corev1.ConfigMap)) *corev1.ConfigMap {
	src := restorableSource(9, func(d *paasv1beta1.Database) { d.Spec.Version = "16" }, hasVector)
	cm, _ := databasetombstone.New(src, backupNow.Add(-deletedAgo))
	for _, m := range mutate {
		m(cm)
	}
	return cm
}

func TestCreateDatabase_restoreOfADeletedDatabaseWithinTheGracePeriodWorks(t *testing.T) {
	// Arrange: the Database is gone; only its tombstone remains
	c := newClient(t, readyEnvironment(testProject), tombstoneOf(3*24*time.Hour))
	target := backupNow.Add(-5 * time.Hour)

	// Act
	db, err := newService(t, c, database.WithClock(func() time.Time { return backupNow })).CreateDatabase(context.Background(), restoreInput(func(in *database.CreateInput) {
		in.RestoreFrom.TargetTime = &target
	}))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "16", db.Spec.Version, "the version follows the deleted Database, as for a live source")
	require.Equal(t, vector, db.Spec.Extensions, "and so do the extensions, which are in the backup")
	require.Equal(t, dbID(9), db.Spec.RestoreFrom.DatabaseID)
}

func TestCreateDatabase_restoreOfADeletedDatabaseIsRefusedWhenItCannotBeRestored(t *testing.T) {
	cases := []struct {
		name   string
		cm     *corev1.ConfigMap
		mutate func(*database.CreateInput)
	}{
		{"the grace period is over", tombstoneOf(databasetombstone.Retention + time.Second), nil},
		{"the tombstone belongs to another project", tombstoneOf(time.Hour, func(cm *corev1.ConfigMap) {
			cm.Labels[paasv1beta1.LabelProjectID] = "other-project"
		}), nil},
		{"target is before the earliest recovery point", tombstoneOf(time.Hour), func(in *database.CreateInput) {
			in.RestoreFrom.TargetTime = new(backupNow.Add(-8 * 24 * time.Hour))
		}},
		{"storage is smaller than the deleted database", tombstoneOf(time.Hour), func(in *database.CreateInput) { in.StorageGB = 10 }},
		{"version differs from the deleted database", tombstoneOf(time.Hour), func(in *database.CreateInput) { in.Version = "17" }},
		{"the tombstone is damaged", tombstoneOf(time.Hour, func(cm *corev1.ConfigMap) { delete(cm.Data, "storageGB") }), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			c := newClient(t, readyEnvironment(testProject), tc.cm)
			in := restoreInput()
			if tc.mutate != nil {
				tc.mutate(&in)
			}

			// Act
			_, err := newService(t, c, database.WithClock(func() time.Time { return backupNow })).CreateDatabase(context.Background(), in)

			// Assert
			require.ErrorIs(t, err, database.ErrInvalidArgument)
			require.Empty(t, listDatabases(t, c), "nothing is created")
		})
	}
}

func TestCreateDatabase_aLiveSourceWinsOverAStaleTombstoneOfTheSameId(t *testing.T) {
	// Arrange: the id was deleted and its tombstone is still there, yet a Database of that id exists
	c := newClient(t, readyEnvironment(testProject), restorableSource(9, func(d *paasv1beta1.Database) { d.Spec.Version = "17" }), tombstoneOf(time.Hour))

	// Act
	db, err := newService(t, c, database.WithClock(func() time.Time { return backupNow })).CreateDatabase(context.Background(), restoreInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, "17", db.Spec.Version)
}

func TestCreateDatabase_restoreOfADatabaseInTheMiddleOfBeingDeletedStillWorks(t *testing.T) {
	// Arrange: its backups are what a restore after a mistaken delete needs
	src := restorableSource(9, func(d *paasv1beta1.Database) {
		d.DeletionTimestamp = &metav1.Time{Time: backupNow}
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
	})
	c := newClient(t, readyEnvironment(testProject), src)

	// Act
	_, err := newService(t, c, database.WithClock(func() time.Time { return backupNow })).CreateDatabase(context.Background(), restoreInput())

	// Assert
	require.NoError(t, err)
}
