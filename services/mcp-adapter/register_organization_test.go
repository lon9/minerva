package mcpadapter

import (
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	"testing"

	// Importing the generated Organization package for its side effects is
	// what makes OrganizationService's proto-annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles
	// (organization-service-implementation-todo.md Phase 6: "MCP Adapter統合
	// (proto annotationからの自動生成が既存の仕組みでそのまま拾うはずだが確認
	// する)" - this test is that confirmation, mirroring
	// register_project_test.go's precedent).
	_ "github.com/lon9/minerva/proto/paas/organization/v1"
)

func TestRegisterAll_exposesOrganizationReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"organization_get_organization",
		"organization_list_organizations",
		"organization_list_members",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

func TestRegisterAll_exposesOrganizationDestructiveTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"organization_remove_member",
	} {
		assertDestructiveTool(t, tools, name)
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_organization(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"organization_create_organization",
	} {
		assertWriteTool(t, tools, name)
	}
}
