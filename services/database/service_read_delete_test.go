package database_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/services/database"
)

func TestGetDatabase_ReturnsTheStoredDatabase(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db")))

	// Act
	db, err := svc.GetDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "orders-db", db.Spec.DisplayName)
}

func TestGetDatabase_ConvertsToProtoWithNameAndEtag(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	db := getDatabase(t, c, dbID(1))

	// Act
	got := database.DatabaseToProto(db)

	// Assert
	require.Equal(t, "orders-db", got.GetName())
	require.Equal(t, etag.FromResourceVersion(db.ResourceVersion), got.GetEtag())
	require.NotEmpty(t, got.GetEtag())
}

func TestGetDatabase_HidesWhetherAnIdExistsFromAnotherProject(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment("proj-other"), existingDatabase(1, "orders-db")))

	// Act
	_, foreign := svc.GetDatabase(context.Background(), testProject, testEnvID, dbID(1))
	_, missing := svc.GetDatabase(context.Background(), testProject, testEnvID, dbID(9))

	// Assert
	require.ErrorIs(t, foreign, database.ErrDatabaseNotFound)
	require.ErrorIs(t, missing, database.ErrDatabaseNotFound)
}

func TestGetDatabase_RejectsMalformedIdentifiers(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject)))
	cases := map[string][3]string{
		"empty project":      {"", testEnvID, dbID(1)},
		"malformed env":      {testProject, "Not_A_Label", dbID(1)},
		"malformed database": {testProject, testEnvID, "app-0000000001"},
	}
	for name, ids := range cases {
		t.Run(name, func(t *testing.T) {
			// Act
			_, err := svc.GetDatabase(context.Background(), ids[0], ids[1], ids[2])

			// Assert
			require.ErrorIs(t, err, database.ErrInvalidArgument)
		})
	}
}

func TestListDatabases_PagesInNameOrder(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject),
		existingDatabase(3, "c"), existingDatabase(1, "a"), existingDatabase(2, "b"))
	svc := newService(t, c)

	// Act
	first, next, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "", 2, "")
	require.NoError(t, err)
	second, nextAfterLast, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "", 2, next)

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{dbID(1), dbID(2)}, names(first))
	require.NotEmpty(t, next)
	require.Equal(t, []string{dbID(3)}, names(second))
	require.Empty(t, nextAfterLast)
}

func TestListDatabases_ANameFilterKeepsOnlyThatDatabase(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "a"), existingDatabase(2, "b")))

	// Act
	hit, _, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "b", 0, "")
	miss, _, missErr := svc.ListDatabases(context.Background(), testProject, testEnvID, "nope", 0, "")

	// Assert
	require.NoError(t, err)
	require.NoError(t, missErr)
	require.Equal(t, []string{dbID(2)}, names(hit))
	require.Empty(t, miss)
}

func TestListDatabases_OnlyListsTheEnvironmentsOwnNamespace(t *testing.T) {
	// Arrange
	elsewhere := existingDatabase(2, "b", func(d *paasv1beta1.Database) { d.Namespace = "env-env-other" })
	svc := newService(t, newClient(t, readyEnvironment(testProject), existingDatabase(1, "a"), elsewhere))

	// Act
	items, _, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{dbID(1)}, names(items))
}

func TestListDatabases_AnEnvironmentWithoutACRDYetHasNoDatabases(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t))

	// Act
	items, next, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "", 0, "")

	// Assert
	require.NoError(t, err)
	require.Empty(t, items)
	require.Empty(t, next)
}

func TestListDatabases_ReportsAnotherProjectsEnvironmentAsNotFound(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment("proj-other")))

	// Act
	_, _, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "", 0, "")

	// Assert
	require.ErrorIs(t, err, envensure.ErrEnvironmentNotFound)
}

func TestListDatabases_RejectsAMalformedPageToken(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject)))

	// Act
	_, _, err := svc.ListDatabases(context.Background(), testProject, testEnvID, "", 0, "%%%not-a-token")

	// Assert
	require.ErrorIs(t, err, database.ErrInvalidArgument)
}

func TestDeleteDatabase_RefusesWhileDeletionProtectionIsOn(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	quota := &fakeQuota{}

	// Act
	err := newService(t, c, database.WithQuota(quota)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, err, database.ErrDeletionProtected)
	require.Len(t, listDatabases(t, c), 1)
	require.Empty(t, quota.deltas, "nothing was freed, so nothing is returned")
}

func TestDeleteDatabase_DeletesAnUnprotectedDatabaseAndReturnsItsQuotaUnits(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.DeletionProtection = false
	}))
	quota := &fakeQuota{}

	// Act
	err := newService(t, c, database.WithQuota(quota)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Empty(t, listDatabases(t, c))
	require.Equal(t, []int{-4}, quota.deltas)
}

func TestDeleteDatabase_ReturnsTheUnitOnlyOnceWhenTheObjectIsAlreadyGone(t *testing.T) {
	// Arrange: the Get sees the Database, a concurrent delete wins, and our Delete finds nothing.
	svc, quota := racingDelete(t)

	// Act
	err := svc.DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err, "deleting something already deleted is not an error")
	require.Empty(t, quota.deltas, "the delete that lost the race must not return the unit a second time")
}

func TestDeleteDatabase_StillSucceedsWhenReturningTheQuotaUnitsFails(t *testing.T) {
	// Arrange: the Database is gone either way; a failed give-back is logged, not surfaced.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.DeletionProtection = false
	}))
	quota := &fakeQuota{returnErr: errors.New("project service down")}

	// Act
	err := newService(t, c, database.WithQuota(quota)).DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Empty(t, listDatabases(t, c))
	require.Equal(t, []int{-4}, quota.deltas)
}

func racingDelete(t *testing.T) (*database.Service, *fakeQuota) {
	t.Helper()
	unprotected := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) { d.Spec.DeletionProtection = false })
	c := newClientWithDeleteNotFound(t, readyEnvironment(testProject), unprotected)
	quota := &fakeQuota{}
	return newService(t, c, database.WithQuota(quota)), quota
}

func TestDeleteDatabase_ReportsMissingAndForeignDatabasesAsNotFound(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment("proj-other"), existingDatabase(1, "orders-db")))

	// Act
	foreign := svc.DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))
	missing := svc.DeleteDatabase(context.Background(), testProject, testEnvID, dbID(9))

	// Assert
	require.ErrorIs(t, foreign, database.ErrDatabaseNotFound)
	require.ErrorIs(t, missing, database.ErrDatabaseNotFound)
}

func TestDeleteDatabase_AlreadyDeletingIsASuccessThatReturnsNothing(t *testing.T) {
	// Arrange: a second DeleteDatabase while the finalizer still holds the object.
	deleting := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		now := metav1.Now()
		d.DeletionTimestamp = &now
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
		d.Spec.DeletionProtection = false
	})
	quota := &fakeQuota{}
	svc := newService(t, newClient(t, readyEnvironment(testProject), deleting), database.WithQuota(quota))

	// Act
	err := svc.DeleteDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.Empty(t, quota.deltas, "the unit was returned by the delete that started the deletion")
}

func TestStopDatabase_SuspendsAndIsIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	svc := newService(t, c)

	// Act
	stopped, err := svc.StopDatabase(context.Background(), testProject, testEnvID, dbID(1))
	again, againErr := svc.StopDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.True(t, stopped.Spec.Suspended)
	require.NoError(t, againErr)
	require.True(t, again.Spec.Suspended)
	require.True(t, getDatabase(t, c, dbID(1)).Spec.Suspended)
}

func TestForceStopDatabase_SuspendsAndRecordsTheReasonForTheOrchestrator(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	svc := newService(t, c)

	// Act
	_, err := svc.ForceStopDatabase(context.Background(), testProject, testEnvID, dbID(1), "abuse report #42")

	// Assert
	require.NoError(t, err)
	got := getDatabase(t, c, dbID(1))
	require.True(t, got.Spec.Suspended)
	require.Equal(t, "abuse report #42", got.Annotations[paasv1beta1.AnnotationForceStopReason])
}

func TestStartDatabase_ClearsTheForceStopReason(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))
	svc := newService(t, c)
	_, err := svc.ForceStopDatabase(context.Background(), testProject, testEnvID, dbID(1), "abuse report #42")
	require.NoError(t, err)

	// Act
	_, err = svc.StartDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	got := getDatabase(t, c, dbID(1))
	require.False(t, got.Spec.Suspended)
	require.NotContains(t, got.Annotations, paasv1beta1.AnnotationForceStopReason)
}

func TestStopDatabase_WorksOnAProtectedDatabase(t *testing.T) {
	// Arrange: stopping is not destruction; the protection only guards deletion.
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, err := newService(t, c).StopDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
}

func TestStartDatabase_ResumesAndIsIdempotent(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.Spec.Suspended = true
	}))
	svc := newService(t, c)

	// Act
	started, err := svc.StartDatabase(context.Background(), testProject, testEnvID, dbID(1))
	again, againErr := svc.StartDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.NoError(t, err)
	require.False(t, started.Spec.Suspended)
	require.NoError(t, againErr)
	require.False(t, again.Spec.Suspended)
}

func TestStopAndStart_RefuseADatabaseThatIsBeingDeleted(t *testing.T) {
	// Arrange
	deleting := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		now := metav1.Now()
		d.DeletionTimestamp = &now
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
	})
	svc := newService(t, newClient(t, readyEnvironment(testProject), deleting))

	// Act
	_, stopErr := svc.StopDatabase(context.Background(), testProject, testEnvID, dbID(1))
	_, startErr := svc.StartDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, stopErr, database.ErrDatabaseDeleting)
	require.ErrorIs(t, startErr, database.ErrDatabaseDeleting)
}

func TestStopAndStart_ReportAMissingDatabaseAsNotFound(t *testing.T) {
	// Arrange
	svc := newService(t, newClient(t, readyEnvironment(testProject)))

	// Act
	_, stopErr := svc.StopDatabase(context.Background(), testProject, testEnvID, dbID(1))
	_, startErr := svc.StartDatabase(context.Background(), testProject, testEnvID, dbID(1))

	// Assert
	require.ErrorIs(t, stopErr, database.ErrDatabaseNotFound)
	require.ErrorIs(t, startErr, database.ErrDatabaseNotFound)
}

func names(items []paasv1beta1.Database) []string {
	out := make([]string, len(items))
	for i := range items {
		out[i] = items[i].Name
	}
	return out
}

// newClientWithDeleteNotFound makes every Database delete fail as NotFound, as if a
// concurrent deleter had removed the object between our read and our delete.
func newClientWithDeleteNotFound(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	notFound := interceptor.Funcs{Delete: func(ctx context.Context, cl client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
		if _, ok := obj.(*paasv1beta1.Database); ok {
			return apierrors.NewNotFound(paasv1beta1.GroupVersion.WithResource("databases").GroupResource(), obj.GetName())
		}
		return cl.Delete(ctx, obj, opts...)
	}}
	return newClientWith(t, notFound, objs...)
}
