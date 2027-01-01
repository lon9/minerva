package database_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/database"
)

func TestPermissionSpecs_declareEveryCheckedKeyAtItsTier(t *testing.T) {
	// Arrange
	want := map[string]rbac.Tier{
		"database.databases.read":   rbac.TierReader,
		"database.databases.create": rbac.TierWriter,
		"database.databases.update": rbac.TierWriter,
		"database.databases.delete": rbac.TierWriter,
		// Stopping, starting and taking a backup are operational actions with their own keys, so a
		// role can carry them without being able to change the Database's spec.
		"database.databases.stop":  rbac.TierWriter,
		"database.databases.start": rbac.TierWriter,
		"database.backups.create":  rbac.TierWriter,
		// The password is as sensitive as a write: a reader must not be able to take it.
		"database.credentials.read":   rbac.TierWriter,
		"database.credentials.rotate": rbac.TierWriter,
		// A restore copies the data of one Database into another that its owner then holds.
		"database.databases.restore": rbac.TierWriter,
	}

	// Act
	got := map[string]rbac.Tier{}
	for _, spec := range database.PermissionSpecs {
		got[spec.Key] = spec.Tier
	}

	// Assert
	require.Equal(t, want, got)
}

func TestAllPermissionKeys_matchTheDeclaredCatalog(t *testing.T) {
	// Arrange
	var declared []string
	for _, spec := range database.PermissionSpecs {
		declared = append(declared, spec.Key)
	}

	// Act / Assert: every key an RPC checks is in the catalog, and nothing else is, so no key is
	// declared that no RPC enforces.
	require.ElementsMatch(t, declared, database.AllPermissionKeys)
}
