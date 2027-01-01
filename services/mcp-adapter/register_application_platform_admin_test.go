package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated Application package for its side effects is what
	// makes ApplicationPlatformAdminService's annotated RPC discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035), the same
	// way register_organization_test.go confirms OrganizationService.
	_ "github.com/lon9/minerva/proto/paas/application/v1"
)

// TestRegisterAll_exposesListOrphanedResourcesToOperatorsOnly guards ADR-0036:
// the orphan list reads every tenant's CRD ids and has no CheckPermission
// guard (is_operator only), so a Tenant-facing listener must never expose it.
func TestRegisterAll_exposesListOrphanedResourcesToOperatorsOnly(t *testing.T) {
	const name = "application_platform_admin_list_orphaned_resources"

	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	assertReadOnlyTool(t, operatorTools, name)
	if _, ok := tenantTools[name]; ok {
		t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
	}
}
