package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated Metering package for its side effects makes
	// MeteringPlatformAdminService's annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035), the same
	// way register_application_platform_admin_test.go confirms its service.
	_ "github.com/lon9/minerva/proto/paas/metering/v1"
)

// TestRegisterAll_exposesMeteringPlatformAdminReadsToOperatorsOnly guards
// ADR-0023/0036: the cross-tenant usage reads are guarded only by the
// is_operator claim, so a Tenant-facing listener must never expose them.
func TestRegisterAll_exposesMeteringPlatformAdminReadsToOperatorsOnly(t *testing.T) {
	names := []string{
		"metering_platform_admin_get_organization_usage",
		"metering_platform_admin_list_usage_across_projects",
		"metering_platform_admin_get_collector_status",
	}

	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	for _, name := range names {
		assertReadOnlyTool(t, operatorTools, name)
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
}
