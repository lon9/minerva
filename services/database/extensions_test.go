package database_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/database"
)

var vector = []paasv1beta1.DatabaseExtension{paasv1beta1.DatabaseExtensionVector}

func hasVector(d *paasv1beta1.Database) { d.Spec.Extensions = vector }

func TestCreateDatabase_StoresTheExtensionsOnce(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := validCreate()
	in.Extensions = []string{"vector", "vector"}

	// Act
	_, err := newService(t, c).CreateDatabase(context.Background(), in)

	// Assert
	require.NoError(t, err)
	require.Equal(t, vector, getDatabase(t, c, dbID(1)).Spec.Extensions)
}

func TestCreateDatabase_RefusesAnExtensionThePlatformDoesNotEnable(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject))
	in := validCreate()
	in.Extensions = []string{"plpython3u"}

	// Act
	_, err := newService(t, c).CreateDatabase(context.Background(), in)

	// Assert
	require.ErrorIs(t, err, database.ErrInvalidArgument)
	require.Empty(t, listDatabases(t, c))
}

func TestUpdateDatabase_AddsAnExtension(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db"))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) { in.Extensions = &[]string{"vector"} }))

	// Assert
	require.NoError(t, err)
	require.Equal(t, vector, getDatabase(t, c, dbID(1)).Spec.Extensions)
}

func TestUpdateDatabase_RefusesToRemoveAnExtension(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), existingDatabase(1, "orders-db", hasVector))

	// Act
	_, err := updateDatabase(t, newService(t, c), context.Background(), update(dbID(1), func(in *change) { in.Extensions = &[]string{} }))

	// Assert
	require.ErrorIs(t, err, database.ErrInvalidArgument)
	require.Equal(t, vector, getDatabase(t, c, dbID(1)).Spec.Extensions)
}

func TestCreateDatabase_aRestoreKeepsTheExtensionsOfALiveSource(t *testing.T) {
	// Arrange
	c := newClient(t, readyEnvironment(testProject), restorableSource(9, hasVector))
	svc := newService(t, c, database.WithClock(func() time.Time { return backupNow }))

	// Act
	db, err := svc.CreateDatabase(context.Background(), restoreInput())

	// Assert
	require.NoError(t, err)
	require.Equal(t, vector, db.Spec.Extensions)
}
