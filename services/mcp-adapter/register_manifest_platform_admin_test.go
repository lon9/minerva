package mcpadapter

import (
	"strings"
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// The common templates reach every Project and are guarded by the is_operator
// claim alone, so a tenant listener must never expose them (ADR-0023/0036).
func TestRegisterAll_exposesCommonTemplatesToOperatorsOnly(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	assertReadOnlyTool(t, operatorTools, "manifest_platform_admin_list_common_templates")
	assertReadOnlyTool(t, operatorTools, "manifest_platform_admin_get_common_template")
	assertDestructiveTool(t, operatorTools, "manifest_platform_admin_create_common_template")
	assertDestructiveTool(t, operatorTools, "manifest_platform_admin_add_common_template_version")
	assertDestructiveTool(t, operatorTools, "manifest_platform_admin_delete_common_template")
	for name := range tenantTools {
		if strings.HasPrefix(name, "manifest_platform_admin_") {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
	assertDestructiveTool(t, tenantTools, "manifest_publish_template")
	assertDestructiveTool(t, tenantTools, "manifest_unpublish_template")
}
