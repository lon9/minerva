package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated Database package for its side effects makes
	// DatabasePlatformAdminService's annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035).
	_ "github.com/lon9/minerva/proto/paas/database/v1"
)

// TestRegisterAll_exposesDatabasePlatformAdminToOperatorsOnly guards
// ADR-0023/0036: the cross-project Database views and the forced stop are
// guarded only by the is_operator claim, so Tenants must never see them.
func TestRegisterAll_exposesDatabasePlatformAdminToOperatorsOnly(t *testing.T) {
	const listName = "database_platform_admin_list_databases_across_projects"
	const forceStopName = "database_platform_admin_force_stop_database"

	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	assertReadOnlyTool(t, operatorTools, listName)
	assertDestructiveTool(t, operatorTools, forceStopName)
	for _, name := range []string{listName, forceStopName} {
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
}
