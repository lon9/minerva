package mcpadapter

import (
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	"testing"

	// Importing the generated Project package for its side effects is what
	// makes ProjectService's proto-annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles
	// (mcp-adapter-implementation-todo.md Phase 2).
	_ "github.com/lon9/minerva/proto/paas/project/v1"
)

func TestRegisterAll_exposesProjectReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"project_list_projects",
		"project_get_project",
		"project_list_environments",
		"project_list_enabled_services",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

func TestRegisterAll_exposesProjectDestructiveTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"project_delete_project",
		"project_delete_environment",
	} {
		assertDestructiveTool(t, tools, name)
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_project(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"project_create_environment",
		"project_create_project",
		"project_disable_service",
		"project_enable_service",
	} {
		assertWriteTool(t, tools, name)
	}
}
