package database_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/managedlabel"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/services/database"
)

var managedByStackA = map[string]string{managedlabel.Key: "stack-a"}

func labelsUpdate(id string, labels map[string]string, paths ...string) database.UpdateInput {
	return database.UpdateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, DatabaseID: id,
		Resource:   &databasev1.Database{Labels: labels},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: paths},
	}
}

func TestCreateDatabase_StoresTheManagedByLabelBesideTheInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	in := validCreate()
	in.Labels = managedByStackA

	db, err := newService(t, c).CreateDatabase(context.Background(), in)

	require.NoError(t, err)
	require.Equal(t, "stack-a", db.Labels[managedlabel.Key])
	require.Equal(t, testProject, db.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, db.Name, db.Labels[paasv1beta1.LabelDatabaseID])
}

func TestCreateDatabase_RejectsAnyOtherLabelKeyAndCreatesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject))
	in := validCreate()
	in.Labels = map[string]string{"team": "x"}

	_, err := newService(t, c).CreateDatabase(context.Background(), in)

	require.ErrorIs(t, err, database.ErrInvalidArgument)
	require.Empty(t, listDatabases(t, c))
}

func TestUpdateDatabase_SetsLabelsAndKeepsTheSpecAndInternalLabels(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	updated, err := updateDatabase(t, newService(t, c), context.Background(), labelsUpdate(dbID(1), managedByStackA, "labels"))

	require.NoError(t, err)
	require.Equal(t, "stack-a", updated.Labels[managedlabel.Key])
	stored := getDatabase(t, c, dbID(1))
	require.Equal(t, "stack-a", stored.Labels[managedlabel.Key])
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
	require.Equal(t, paasv1beta1.DatabasePlanSmall, stored.Spec.Plan, "the spec is untouched")
	require.True(t, stored.Spec.DeletionProtection)
}

func TestUpdateDatabase_AnEmptyLabelsMaskRemovesTheManagedByLabelOnly(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(db *paasv1beta1.Database) {
		db.Labels[managedlabel.Key] = "stack-a"
	}))

	_, err := updateDatabase(t, newService(t, c), context.Background(), labelsUpdate(dbID(1), nil, "labels"))

	require.NoError(t, err)
	stored := getDatabase(t, c, dbID(1))
	require.NotContains(t, stored.Labels, managedlabel.Key)
	require.Equal(t, testProject, stored.Labels[paasv1beta1.LabelProjectID])
}

func TestUpdateDatabase_AMaskWithoutLabelsKeepsTheManagedByLabel(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", func(db *paasv1beta1.Database) {
		db.Labels[managedlabel.Key] = "stack-a"
	}))

	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) {
		in.DisplayName = new("orders-primary")
	}))

	require.NoError(t, err)
	require.Equal(t, "stack-a", getDatabase(t, c, dbID(1)).Labels[managedlabel.Key])
}

func TestUpdateDatabase_RejectsAnyOtherLabelKeyAndChangesNothing(t *testing.T) {
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	_, err := updateDatabase(t, newService(t, c), context.Background(), labelsUpdate(dbID(1), map[string]string{"team": "x"}, "labels"))

	require.ErrorIs(t, err, database.ErrInvalidArgument)
	require.NotContains(t, getDatabase(t, c, dbID(1)).Labels, "team")
}
