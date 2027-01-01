package database_test

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/database"
)

// fakeClusters is a kubeclient.Routed source over in-memory clusters.
type fakeClusters struct {
	clients map[string]client.Client
	// unreachable names clusters whose Client() fails.
	unreachable map[string]bool
}

func (f fakeClusters) Client(id string) (client.Client, error) {
	if f.unreachable[id] {
		return nil, errors.New("cluster " + id + " unreachable")
	}
	c, ok := f.clients[id]
	if !ok {
		return nil, errors.New("unknown cluster " + id)
	}
	return c, nil
}

func (f fakeClusters) ClusterIDs() []string {
	ids := make([]string, 0, len(f.clients))
	for id := range f.clients {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func inProject(project string) func(*paasv1beta1.Database) {
	return func(d *paasv1beta1.Database) { d.Labels[paasv1beta1.LabelProjectID] = project }
}

func TestProjectDatabaseDeleter_DeletesEveryDatabaseOfTheProjectEvenWhenProtected(t *testing.T) {
	// Arrange: db 1 is protected, db 2 sits in a second Environment, db 3 belongs to someone else.
	secondEnv := func(d *paasv1beta1.Database) { d.Namespace = "env-env-two" }
	c := newClient(t,
		existingDatabase(1, "a"),
		existingDatabase(2, "b", secondEnv),
		existingDatabase(3, "c", inProject("proj-other")))
	d := database.NewProjectDatabaseDeleter(c)

	// Act
	remaining, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 2, remaining)
	left := listDatabases(t, c)
	require.Len(t, left, 1)
	require.Equal(t, dbID(3), left[0].Name, "another Project's Database is untouched")
}

func TestProjectDatabaseDeleter_MarksDatabasesSoNoRestoreTombstoneIsLeft(t *testing.T) {
	// Arrange
	c := newClient(t, existingDatabase(1, "a", func(d *paasv1beta1.Database) { d.Finalizers = []string{paasv1beta1.DatabaseFinalizer} }))
	d := database.NewProjectDatabaseDeleter(c)

	// Act: the finalizer keeps the object, so the mark is still readable
	_, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Len(t, listDatabases(t, c), 1)
	for _, db := range listDatabases(t, c) {
		require.Equal(t, "true", db.Annotations[paasv1beta1.AnnotationSkipTombstone])
	}
}

func TestProjectDatabaseDeleter_KeepsReportingDatabasesStillTerminatingUntilTheyAreGone(t *testing.T) {
	// Arrange: the finalizer holds the object, as the Orchestrator does until the volumes are gone.
	held := existingDatabase(1, "a", func(d *paasv1beta1.Database) { d.Finalizers = []string{paasv1beta1.DatabaseFinalizer} })
	c := newClient(t, held)
	d := database.NewProjectDatabaseDeleter(c)

	// Act
	first, err := d.DeleteProjectDatabases(context.Background(), testProject)
	require.NoError(t, err)
	second, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert: a repeated call is the polling the cascade relies on.
	require.NoError(t, err)
	require.Equal(t, 1, first)
	require.Equal(t, 1, second, "still terminating, so the cascade keeps waiting")
	require.NotNil(t, getDatabase(t, c, dbID(1)).DeletionTimestamp)

	// Act: the Orchestrator removes the finalizer.
	stuck := getDatabase(t, c, dbID(1))
	stuck.Finalizers = nil
	require.NoError(t, c.Update(context.Background(), stuck))
	third, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Zero(t, third)
}

func TestProjectDatabaseDeleter_ProjectWithNoDatabasesIsDone(t *testing.T) {
	// Arrange
	d := database.NewProjectDatabaseDeleter(newClient(t))

	// Act
	remaining, err := d.DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Zero(t, remaining)
}

func TestProjectDatabaseDeleter_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange: an empty id must never degrade into "every Database".
	c := newClient(t, existingDatabase(1, "a"))

	// Act
	_, err := database.NewProjectDatabaseDeleter(c).DeleteProjectDatabases(context.Background(), "")

	// Assert
	require.ErrorIs(t, err, database.ErrInvalidArgument)
	require.Len(t, listDatabases(t, c), 1)
}

func TestProjectDatabaseDeleter_DoesNotRequireTheDatabaseToBeUnsuspended(t *testing.T) {
	// Arrange: a hibernated Database is deleted like any other.
	c := newClient(t, existingDatabase(1, "a", func(d *paasv1beta1.Database) {
		d.Spec.Suspended = true
		d.Status.Phase = paasv1beta1.DatabasePhaseStopped
		d.Status.Conditions = []metav1.Condition{{Type: paasv1beta1.ConditionDatabaseReady, Status: metav1.ConditionFalse, Reason: "Stopped"}}
	}))

	// Act
	_, err := database.NewProjectDatabaseDeleter(c).DeleteProjectDatabases(context.Background(), testProject)

	// Assert
	require.NoError(t, err)
	require.Empty(t, listDatabases(t, c))
}
