package kv_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/kv"
)

func TestPermissionSpecs_declareEveryCheckedKeyAtItsTier(t *testing.T) {
	// Arrange
	want := map[string]rbac.Tier{
		"kv.stores.read":   rbac.TierReader,
		"kv.stores.create": rbac.TierWriter, "kv.stores.update": rbac.TierWriter, "kv.stores.delete": rbac.TierWriter,
		"kv.stores.stop": rbac.TierWriter, "kv.stores.start": rbac.TierWriter,
		// The password is never readable from the reader tier.
		"kv.credentials.read": rbac.TierWriter, "kv.credentials.rotate": rbac.TierWriter,
	}

	// Act
	got := map[string]rbac.Tier{}
	for _, spec := range kv.PermissionSpecs {
		got[spec.Key] = spec.Tier
	}

	// Assert
	require.Equal(t, want, got)
}

func TestAllPermissionKeys_matchTheDeclaredCatalog(t *testing.T) {
	// Arrange
	var declared []string
	for _, spec := range kv.PermissionSpecs {
		declared = append(declared, spec.Key)
	}

	// Act / Assert: no key is declared that no RPC enforces.
	require.ElementsMatch(t, declared, kv.AllPermissionKeys)
}
