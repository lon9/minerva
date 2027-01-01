package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/database"
)

type fakeStorageExpiry struct {
	got []*storagev1.ExpireSystemBucketPrefixRequest
	err error
}

func (f *fakeStorageExpiry) ExpireSystemBucketPrefix(_ context.Context, in *storagev1.ExpireSystemBucketPrefixRequest, _ ...grpc.CallOption) (*storagev1.ExpireSystemBucketPrefixResponse, error) {
	f.got = append(f.got, in)
	return &storagev1.ExpireSystemBucketPrefixResponse{}, f.err
}

// fakeCleaner records the Databases and Projects whose backups were scheduled for removal.
type fakeCleaner struct {
	databases, projects []string
	err                 error
}

func (f *fakeCleaner) ExpireDatabase(_ context.Context, projectID, databaseID string) error {
	f.databases = append(f.databases, projectID+"/"+databaseID)
	return f.err
}

func (f *fakeCleaner) ExpireProject(_ context.Context, projectID string) error {
	f.projects = append(f.projects, projectID)
	return f.err
}

func TestBackupCleaner_ExpireDatabase_TargetsTheDatabasesBackupPrefixAfterTheGracePeriod(t *testing.T) {
	// Arrange
	storage := &fakeStorageExpiry{}

	// Act
	err := database.NewBackupCleaner(storage).ExpireDatabase(context.Background(), "proj-1", "db-1")

	// Assert
	require.NoError(t, err)
	require.Len(t, storage.got, 1)
	require.Equal(t, "backups", storage.got[0].GetPurpose())
	require.Equal(t, "proj-1/db-1/", storage.got[0].GetPrefix(), "<project>/<database> is where Barman writes (ADR-0118)")
	require.Equal(t, int32(7), storage.got[0].GetExpireAfterDays(), "the restore grace period")
}

func TestBackupCleaner_ExpireProject_TargetsTheWholeProjectPrefixWithoutGrace(t *testing.T) {
	// Arrange
	storage := &fakeStorageExpiry{}

	// Act
	err := database.NewBackupCleaner(storage).ExpireProject(context.Background(), "proj-1")

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1/", storage.got[0].GetPrefix())
	require.Equal(t, int32(1), storage.got[0].GetExpireAfterDays(), "the shortest period the lifecycle rule allows")
}

func TestBackupCleaner_RefusesEmptyIDsThatWouldWidenThePrefix(t *testing.T) {
	// Arrange
	storage := &fakeStorageExpiry{}
	cleaner := database.NewBackupCleaner(storage)

	// Act
	err1 := cleaner.ExpireProject(context.Background(), "")
	err2 := cleaner.ExpireDatabase(context.Background(), "proj-1", "")

	// Assert
	require.ErrorIs(t, err1, database.ErrInvalidArgument)
	require.ErrorIs(t, err2, database.ErrInvalidArgument)
	require.Empty(t, storage.got, "an empty id would expire a whole Project's, or everyone's, backups")
}

func TestDeleteDatabase_SchedulesItsBackupsForRemovalAfterTheDeleteSucceeds(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.DeletionProtection = false
	}))
	cleaner := &fakeCleaner{}

	// Act
	err := newService(t, c, database.WithBackupCleaner(cleaner)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{testProject + "/" + dbID(1)}, cleaner.databases)
}

func TestDeleteDatabase_KeepsBackupsOfAProtectedDatabase(t *testing.T) {
	// Arrange: expiring the backups of a Database that was not deleted would destroy a live one's
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	cleaner := &fakeCleaner{}

	// Act
	err := newService(t, c, database.WithBackupCleaner(cleaner)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrDeletionProtected)
	require.Empty(t, cleaner.databases)
}

func TestDeleteDatabase_StillSucceedsWhenSchedulingTheBackupRemovalFails(t *testing.T) {
	// Arrange: the Database is gone either way; the failure is logged, not surfaced
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.DeletionProtection = false
	}))
	cleaner := &fakeCleaner{err: errors.New("storage down")}

	// Act
	err := newService(t, c, database.WithBackupCleaner(cleaner)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Empty(t, listDatabases(t, c))
}

func TestProjectDatabaseDeleter_SchedulesTheProjectsBackupsForRemoval(t *testing.T) {
	// Arrange
	c := newClient(t, existingDatabase(1, "a"))
	cleaner := &fakeCleaner{}
	d := database.NewProjectDatabaseDeleter(c, database.WithProjectBackupCleaner(cleaner))

	// Act
	_, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{testProject}, cleaner.projects)
}

func TestProjectDatabaseDeleter_FailsThePassWhenSchedulingTheBackupRemovalFails(t *testing.T) {
	// Arrange: the cascade driver retries a failed pass, so the cleanup is not silently lost
	c := newClient(t, existingDatabase(1, "a"))
	d := database.NewProjectDatabaseDeleter(c, database.WithProjectBackupCleaner(&fakeCleaner{err: errors.New("storage down")}))

	// Act
	_, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.Error(t, err)
}
