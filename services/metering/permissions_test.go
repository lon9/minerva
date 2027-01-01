package metering_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/metering"
)

func TestPermissionSpecs_declareTheUsageReadKeyAtTheReaderTier(t *testing.T) {
	// Arrange
	want := map[string]rbac.Tier{"metering.usage.read": rbac.TierReader}

	// Act
	got := map[string]rbac.Tier{}
	for _, spec := range metering.PermissionSpecs {
		got[spec.Key] = spec.Tier
	}

	// Assert
	require.Equal(t, want, got)
}

func TestAllPermissionKeys_matchTheDeclaredCatalog(t *testing.T) {
	// Arrange
	var declared []string
	for _, spec := range metering.PermissionSpecs {
		declared = append(declared, spec.Key)
	}

	// Act / Assert: every key an RPC checks is declared, and nothing else is.
	require.ElementsMatch(t, declared, metering.AllPermissionKeys)
}
