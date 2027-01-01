package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/database"
)

// held is an unprotected Database that stays visible after Delete (the Orchestrator's
// finalizer holds it), so the test can read what the deleter marked on it.
func held(n int, mutate ...func(*paasv1beta1.Database)) *paasv1beta1.Database {
	return existingDatabase(n, "db", append([]func(*paasv1beta1.Database){func(d *paasv1beta1.Database) {
		d.Spec.DeletionProtection = false
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
	}}, mutate...)...)
}

func TestDeleteEnvironmentDatabases_RefusesWhenAnyDatabaseIsProtectedAndTouchesNothing(t *testing.T) {
	// Arrange: one unprotected, one protected
	c := newClient(t, readyEnvironment(testProject), held(1), existingDatabase(2, "keep"))
	quota, cleaner := &fakeQuota{}, &fakeCleaner{}

	// Act
	err := newService(t, c, database.WithQuota(quota), database.WithBackupCleaner(cleaner)).
		DeleteEnvironmentDatabases(context.Background(), testProject, testEnvID)

	// Assert
	require.ErrorIs(t, err, database.ErrEnvironmentHasProtectedDatabase)
	require.Contains(t, err.Error(), dbID(2))
	require.Nil(t, getDatabase(t, c, dbID(1)).DeletionTimestamp, "the unprotected one must not be deleted first")
	require.Empty(t, quota.deltas)
	require.Empty(t, cleaner.databases)
}

func TestDeleteEnvironmentDatabases_DeletesWithoutATombstoneReturnsQuotaAndExpiresBackups(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), held(1), held(2))
	quota, cleaner := &fakeQuota{}, &fakeCleaner{}

	// Act
	err := newService(t, c, database.WithQuota(quota), database.WithBackupCleaner(cleaner)).
		DeleteEnvironmentDatabases(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
	for _, n := range []int{1, 2} {
		db := getDatabase(t, c, dbID(n))
		require.NotNil(t, db.DeletionTimestamp)
		require.Equal(t, "true", db.Annotations[paasv1beta1.AnnotationSkipTombstone],
			"the Namespace is going, so a tombstone could not be written and would only fail the finalizer")
	}
	require.Equal(t, []int{-4, -4}, quota.deltas)
	require.ElementsMatch(t, []string{testProject + "/" + dbID(1), testProject + "/" + dbID(2)}, cleaner.databases)
}

func TestDeleteEnvironmentDatabases_ADatabaseAlreadyBeingDeletedReturnsNothingAgain(t *testing.T) {
	// Arrange: an earlier attempt deleted it and returned the units
	now := metav1.Now()
	c := newClient(t, readyEnvironment(testProject), held(1, func(d *paasv1beta1.Database) { d.DeletionTimestamp = &now }))
	quota, cleaner := &fakeQuota{}, &fakeCleaner{}

	// Act
	err := newService(t, c, database.WithQuota(quota), database.WithBackupCleaner(cleaner)).
		DeleteEnvironmentDatabases(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.deltas)
	require.Empty(t, cleaner.databases)
}

func TestDeleteEnvironmentDatabases_StillSucceedsWhenTheGiveBackOrTheExpiryFails(t *testing.T) {
	// Arrange: the Databases are gone either way; bookkeeping failures are logged
	c := newClient(t, readyEnvironment(testProject), held(1))
	quota, cleaner := &fakeQuota{returnErr: errors.New("project service down")}, &fakeCleaner{err: errors.New("storage down")}

	// Act
	err := newService(t, c, database.WithQuota(quota), database.WithBackupCleaner(cleaner)).
		DeleteEnvironmentDatabases(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
	require.NotNil(t, getDatabase(t, c, dbID(1)).DeletionTimestamp)
}

func TestDeleteEnvironmentDatabases_AnEnvironmentWithoutACRDHasNothingToDelete(t *testing.T) {
	// Arrange: no Environment object in the cluster
	c := newClient(t)

	// Act
	err := newService(t, c).DeleteEnvironmentDatabases(context.Background(), testProject, testEnvID)

	// Assert
	require.NoError(t, err)
}

func TestDeleteEnvironmentDatabases_RefusesAnEnvironmentOfAnotherProject(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment("proj-other"), held(1))

	// Act
	err := newService(t, c).DeleteEnvironmentDatabases(context.Background(), testProject, testEnvID)

	// Assert
	require.ErrorIs(t, err, envensure.ErrProjectMismatch)
	require.Nil(t, getDatabase(t, c, dbID(1)).DeletionTimestamp)
}

func TestDeleteEnvironmentDatabases_RejectsMalformedIdentifiers(t *testing.T) {
	err := newService(t, newClient(t)).DeleteEnvironmentDatabases(context.Background(), "", testEnvID)

	require.ErrorIs(t, err, database.ErrInvalidArgument)
}
