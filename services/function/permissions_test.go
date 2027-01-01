package function_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/rbac"
	"github.com/lon9/minerva/services/function"
)

func tiersByKey() map[string]rbac.Tier {
	out := map[string]rbac.Tier{}
	for _, spec := range function.PermissionSpecs {
		out[spec.Key] = spec.Tier
	}
	return out
}

func TestPermissionSpecs_declareEveryDocumentedKeyAtItsTier(t *testing.T) {
	// Arrange
	want := map[string]rbac.Tier{
		"function.functions.read":   rbac.TierReader,
		"function.functions.create": rbac.TierWriter,
		"function.functions.update": rbac.TierWriter,
		"function.functions.delete": rbac.TierWriter,
		"function.versions.read":    rbac.TierReader,
		"function.versions.create":  rbac.TierWriter,
		"function.versions.update":  rbac.TierWriter,
		"function.sources.read":     rbac.TierWriter,
		"function.functions.invoke": rbac.TierWriter,
	}

	// Act
	got := tiersByKey()

	// Assert
	require.Equal(t, want, got)
}

func TestAllPermissionKeys_excludeKeysNoRPCChecks(t *testing.T) {
	// function.functions.invoke is checked by InvokeFunction as well as workload-auth (ADR-0113).
	require.ElementsMatch(t, []string{
		function.PermissionFunctionsRead, function.PermissionVersionsRead,
		function.PermissionFunctionsCreate, function.PermissionFunctionsUpdate, function.PermissionFunctionsDelete,
		function.PermissionVersionsCreate, function.PermissionVersionsUpdate,
		function.PermissionSourceRead, function.PermissionInvoke,
	}, function.AllPermissionKeys)
}

func TestPredefinedRoleSpecs_invokerCarriesOnlyInvoke(t *testing.T) {
	require.Equal(t, []rbac.PredefinedRoleSpec{
		{Name: "function.invoker", PermissionKeys: []string{"function.functions.invoke"}},
	}, function.PredefinedRoleSpecs)
}
