package secret_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/secret"
)

// Reading a value is an admin-tier key, so neither reader (scout) nor writer
// (tactician) basic roles carry it (ADR-0153 Decision 5).
func TestVersionsAccessIsAdminTierOnly(t *testing.T) {
	tiers := map[string]rbac.Tier{}
	for _, spec := range secret.PermissionSpecs {
		_, dup := tiers[spec.Key]
		require.False(t, dup, "duplicate permission %s", spec.Key)
		tiers[spec.Key] = spec.Tier
	}

	require.Equal(t, rbac.TierAdmin, tiers["secret.versions.access"])
	require.False(t, slices.Contains(secret.ReadPermissionKeys, "secret.versions.access"))
	require.False(t, slices.Contains(secret.WritePermissionKeys, "secret.versions.access"))
	require.Len(t, tiers, len(secret.AllPermissionKeys))
	for _, key := range secret.ReadPermissionKeys {
		require.Equal(t, rbac.TierReader, tiers[key], key)
	}
	for _, key := range secret.WritePermissionKeys {
		require.Equal(t, rbac.TierWriter, tiers[key], key)
	}
}

func TestAccessorRoleCarriesOnlyTheAccessPermission(t *testing.T) {
	require.Equal(t, []rbac.PredefinedRoleSpec{{Name: "secret.accessor", PermissionKeys: []string{"secret.versions.access"}}}, secret.PredefinedRoleSpecs)
}
