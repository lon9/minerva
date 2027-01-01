package mcpadapter

import (
	"testing"

	// Importing the generated IAM package for its side effects is what
	// makes IamAdminService/IamPlatformAdminService's proto-annotated RPCs
	// discoverable by protomcp.RegisterAll via protoregistry.GlobalFiles
	// (mcp-adapter-implementation-todo.md Phase 1).
	_ "github.com/lon9/minerva/proto/paas/iam/v1"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

func TestRegisterAll_exposesIAMAdminReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"iam_admin_get_current_user",
		"iam_admin_list_service_accounts",
		"iam_admin_list_role_bindings",
		"iam_admin_list_groups",
		"iam_admin_list_group_members",
		"iam_admin_list_roles",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

func TestRegisterAll_exposesIAMAdminDestructiveTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"iam_admin_delete_service_account",
		"iam_admin_delete_role_binding",
		"iam_admin_delete_group",
		"iam_admin_delete_custom_role",
	} {
		assertDestructiveTool(t, tools, name)
	}
	// A rotated key outlives the agent's MCP client, so it is not a tool.
	if _, ok := tools["iam_admin_rotate_service_account_key"]; ok {
		t.Error("iam_admin_rotate_service_account_key must not be an MCP tool")
	}
}

// TestRegisterAll_identityProviderTools guards ADR-0120: the login IdP tools
// are operator_only. Create/Update take a client_secret as input, which then
// passes through the LLM's context, so they are confirmed (destructive) and
// their description says so.
func TestRegisterAll_identityProviderTools(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	assertReadOnlyTool(t, operatorTools, "iam_platform_admin_list_identity_providers")
	assertDestructiveTool(t, operatorTools, "iam_platform_admin_set_identity_provider_enabled")
	assertDestructiveTool(t, operatorTools, "iam_platform_admin_delete_identity_provider")

	for _, name := range []string{
		"iam_platform_admin_create_identity_provider",
		"iam_platform_admin_update_identity_provider",
	} {
		assertDestructiveTool(t, operatorTools, name)
		if !containsFold(operatorTools[name].Description, "transcript") {
			t.Errorf("%s description does not warn that client_secret lands in the transcript: %q", name, operatorTools[name].Description)
		}
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
	for _, name := range []string{
		"iam_platform_admin_list_identity_providers",
		"iam_platform_admin_set_identity_provider_enabled",
		"iam_platform_admin_delete_identity_provider",
	} {
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
}

// TestRegisterAll_whoAmIDoesNotCollideWithGetCurrentUser is the regression
// check mcp-adapter-implementation-todo.md Phase 1 calls out explicitly:
// ADR-0035's naming derivation is from the full service name, not a
// shortened one, precisely so IamAdminService.GetCurrentUser and
// IamPlatformAdminService.WhoAmI (both "no-arg, caller's own identity" RPCs)
// resolve to distinct tool names instead of colliding. WhoAmI is
// operator_only (ADR-0036), so both tools are only simultaneously visible
// under AudienceOperator.
func TestRegisterAll_whoAmIDoesNotCollideWithGetCurrentUser(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	assertReadOnlyTool(t, tools, "iam_admin_get_current_user")
}

// TestRegisterAll_platformAdminWhoAmIIsOperatorOnly guards ADR-0036: a
// Tenant-facing listener must not expose IamPlatformAdminService's WhoAmI at
// all, even though IamAdminService.GetCurrentUser (the Tenant equivalent)
// remains visible.
func TestRegisterAll_platformAdminWhoAmIIsOperatorOnly(t *testing.T) {
	tools := listRegisteredTools(t)

	if _, ok := tools["iam_platform_admin_who_am_i"]; ok {
		t.Error(`tool "iam_platform_admin_who_am_i" (operator_only) must not be registered for AudienceTenant`)
	}
	assertReadOnlyTool(t, tools, "iam_admin_get_current_user")
}

// TestRegisterAll_exposesIAMAdminAccessAndAccountGapTools covers the tenant
// RPCs that were previously unexposed: reads are plain read-only tools, while
// rejecting an access request is destructive and confirmed.
func TestRegisterAll_exposesIAMAdminAccessAndAccountGapTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"iam_admin_list_users",
		"iam_admin_get_service_account",
		"iam_admin_get_group",
		"iam_admin_get_role",
		"iam_admin_list_permissions",
		"iam_admin_list_access_requests",
	} {
		assertReadOnlyTool(t, tools, name)
	}
	for _, name := range []string{
		"iam_admin_reject_access_request",
	} {
		assertDestructiveTool(t, tools, name)
	}
}

// TestRegisterAll_platformAdminOperatorGapTools guards the Operator-only tools
// added for the Platform Admin RPCs that had no MCP tool: they reach the
// Operator listener only, and the trusted-only grants are never exposed.
func TestRegisterAll_platformAdminOperatorGapTools(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	for _, name := range []string{
		"iam_platform_admin_list_all_users",
		"iam_platform_admin_list_registered_services",
		"iam_platform_admin_list_project_service_accounts",
		"iam_platform_admin_get_trusted_system_service_by_name",
		"iam_platform_admin_list_access_requests",
		"iam_platform_admin_create_access_request",
		"iam_platform_admin_register_permission",
		"iam_platform_admin_register_predefined_role",
		"iam_platform_admin_withdraw_access_request",
	} {
		if _, ok := operatorTools[name]; !ok {
			t.Errorf("tool %q not registered for AudienceOperator", name)
		}
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
	assertReadOnlyTool(t, operatorTools, "iam_platform_admin_list_all_users")
	assertDestructiveTool(t, operatorTools, "iam_platform_admin_withdraw_access_request")
	assertDestructiveTool(t, operatorTools, "iam_platform_admin_register_predefined_role")

	// The trusted-only grants are published too: the Operator listener forwards
	// the caller's own bearer token, so a trusted system service's token works
	// (a human Operator's token is refused by the server-side guard). They
	// still never reach the Tenant listener.
	for _, name := range []string{
		"iam_platform_admin_grant_project_admin_role",
		"iam_platform_admin_grant_role_to_service_group",
	} {
		assertDestructiveTool(t, operatorTools, name)
		if _, ok := tenantTools[name]; ok {
			t.Errorf("trusted-only tool %q must not be registered for AudienceTenant", name)
		}
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_iam(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"iam_admin_create_custom_role",
		"iam_admin_create_group",
		"iam_admin_create_service_account",
		"iam_admin_remove_group_member",
		"iam_platform_admin_who_am_i",
	} {
		assertWriteTool(t, tools, name)
	}
}

// An agent must not widen anyone's access: what it grants would outlive its MCP
// client (ADR-0034).
func TestRegisterAll_hidesToolsThatGrantAccess(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"iam_admin_create_role_binding",
		"iam_admin_update_custom_role",
		"iam_admin_add_group_member",
		"iam_admin_approve_access_request",
		"iam_admin_create_workload_identity_binding",
		"organization_add_member",
	} {
		if _, ok := tools[name]; ok {
			t.Errorf("%s must not be an MCP tool", name)
		}
	}
}
