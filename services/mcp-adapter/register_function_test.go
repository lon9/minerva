package mcpadapter

import (
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	"testing"

	// Importing the generated Function package for its side effects is what
	// makes FunctionService's proto-annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles
	// (function-implementation-todo.md Phase 7: MCP adapter), mirroring
	// register_organization_test.go's precedent.
	_ "github.com/lon9/minerva/proto/paas/function/v1"
)

func TestRegisterAll_exposesFunctionReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"function_get_function",
		"function_list_functions",
		"function_get_function_version",
		"function_list_function_versions",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

func TestRegisterAll_exposesFunctionDestructiveTools(t *testing.T) {
	tools := listRegisteredTools(t)

	assertDestructiveTool(t, tools, "function_delete_function")
}

func TestRegisterAll_doesNotExposeFunctionPlatformAdminToTenants(t *testing.T) {
	tools := listRegisteredTools(t)

	for name := range tools {
		if name == "function_platform_admin_verify_function_ownership" || name == "function_platform_verify_function_ownership" {
			t.Errorf("tenant audience exposes platform-internal tool %q", name)
		}
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_function(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"function_activate_function_version",
		"function_create_function",
		"function_create_function_version",
		"function_deploy_function",
		"function_update_function",
	} {
		assertWriteTool(t, tools, name)
	}
}
