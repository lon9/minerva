package mcpadapter

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated packages for their side effects makes their
	// annotated RPCs discoverable by protomcp.RegisterAll via
	// protoregistry.GlobalFiles (ADR-0035).
	_ "github.com/lon9/minerva/proto/paas/organization/v1"
	_ "github.com/lon9/minerva/proto/paas/project/v1"
	_ "github.com/lon9/minerva/proto/paas/pubsub/v1"
	_ "github.com/lon9/minerva/proto/paas/routing/v1"
	_ "github.com/lon9/minerva/proto/paas/storage/v1"
)

// maxToolNameLen is the longest tool name MCP clients (and the Claude API)
// accept.
const maxToolNameLen = 64

// remainingPlatformAdminReadOnly are the Platform Admin RPCs that used to
// have no MCP tool and only read state. Trusted-system-service-only RPCs are
// included: the Operator listener forwards the caller's own bearer token, so
// a trusted system service's token works through it (a human Operator's
// token is refused by the server-side guard).
var remainingPlatformAdminReadOnly = []string{
	"iam_platform_admin_list_internal_service_accounts",
	"iam_platform_admin_list_operators",
	"iam_platform_admin_list_trusted_system_services",
	"organization_platform_admin_list_organization_ids_for_principal",
	"organization_platform_admin_list_member_principal_ids",
	"routing_platform_admin_list_all_custom_domains",
	"routing_platform_admin_list_blocked_hostnames",
}

// remainingPlatformAdminWrite are non-destructive write tools: no
// re-confirmation, like every other create/update tool (protomcp labels a
// tool read-only exactly when it is not destructive).
var remainingPlatformAdminWrite = []string{
	"iam_platform_admin_seed_iam_permissions",
	"iam_platform_admin_set_operator_notification_recipient",
	"project_platform_admin_enable_core_services_for_internal_project",
	"project_platform_admin_reserve_quota",
	"pub_sub_platform_admin_resume_account",
	"routing_platform_admin_unblock_hostname",
	"storage_platform_admin_ensure_system_bucket",
}

// remainingPlatformAdminDestructive are the tools that re-confirm a field
// with the user before running: permission grants, secret-returning calls,
// registry changes and abuse-response actions.
var remainingPlatformAdminDestructive = []string{
	"iam_platform_admin_initialize_service_catalog",
	"iam_platform_admin_create_internal_service_account",
	"iam_platform_admin_rotate_service_account_secret",
	"iam_platform_admin_grant_operator",
	"iam_platform_admin_revoke_operator",
	"iam_platform_admin_register_trusted_system_service",
	"iam_platform_admin_revoke_trusted_system_service",
	"iam_platform_admin_grant_project_admin_role",
	"iam_platform_admin_grant_role_to_service_group",
	"organization_platform_admin_ensure_platform_org_membership",
	// A read, but not named Get/List/Query/Peek, so it is not annotated read-only (IMP-33).
	"organization_platform_admin_check_membership",
	"pub_sub_platform_admin_suspend_account",
	"routing_platform_admin_force_release_custom_domain",
	"routing_platform_admin_block_hostname",
	"storage_platform_admin_get_system_bucket_credentials",
	"storage_platform_admin_expire_system_bucket_prefix",
}

// assertNonDestructiveTool checks name is registered and not destructive: it
// needs no re-confirmation.
func assertNonDestructiveTool(t *testing.T, tools map[string]*mcp.Tool, name string) {
	t.Helper()
	tool, ok := tools[name]
	if !ok {
		t.Errorf("tool %q not registered", name)
		return
	}
	if tool.Annotations != nil && tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint {
		t.Errorf("%s.Annotations.DestructiveHint = true, want not destructive", name)
	}
}

func containsFold(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}

// TestRegisterAll_exposesRemainingPlatformAdminToolsToOperatorsOnly guards the
// decision to publish the non-streaming Platform Admin RPCs that had no tool
// on the Operator listener, leaving access control to the server-side guards
// and the client's own tool permissions: each tool reaches AudienceOperator
// and never AudienceTenant. The two login IdP writes are covered by
// TestRegisterAll_identityProviderTools, which also checks their
// client_secret warning.
func TestRegisterAll_exposesRemainingPlatformAdminToolsToOperatorsOnly(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	for _, name := range remainingPlatformAdminReadOnly {
		assertReadOnlyTool(t, operatorTools, name)
	}
	for _, name := range remainingPlatformAdminWrite {
		assertNonDestructiveTool(t, operatorTools, name)
		assertWriteTool(t, operatorTools, name)
	}
	for _, name := range remainingPlatformAdminDestructive {
		assertDestructiveTool(t, operatorTools, name)
	}

	all := append(append(append([]string{}, remainingPlatformAdminReadOnly...), remainingPlatformAdminWrite...), remainingPlatformAdminDestructive...)
	if got, want := len(all), 30; got != want {
		t.Errorf("covered %d RPCs, want %d (the non-streaming Platform Admin RPCs that had no tool, less the two IdP writes tested in register_iam_test.go)", got, want)
	}
	for _, name := range all {
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
}

// TestRegisterAll_trustedOnlyPlatformAdminToolsSayWhichCredentialTheyNeed
// guards the description of the tools whose server-side guard accepts only a
// trusted system service: a human Operator who sees them in the list must be
// told their own credential is refused.
func TestRegisterAll_trustedOnlyPlatformAdminToolsSayWhichCredentialTheyNeed(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"iam_platform_admin_grant_project_admin_role",
		"iam_platform_admin_grant_role_to_service_group",
		"organization_platform_admin_list_organization_ids_for_principal",
		"organization_platform_admin_list_member_principal_ids",
		"organization_platform_admin_ensure_platform_org_membership",
		"project_platform_admin_reserve_quota",
		"pub_sub_platform_admin_suspend_account",
		"pub_sub_platform_admin_resume_account",
		"storage_platform_admin_ensure_system_bucket",
		"storage_platform_admin_get_system_bucket_credentials",
		"storage_platform_admin_expire_system_bucket_prefix",
	} {
		tool, ok := operatorTools[name]
		if !ok {
			t.Errorf("tool %q not registered for AudienceOperator", name)
			continue
		}
		if !containsFold(tool.Description, "trusted system service") {
			t.Errorf("%s description does not say it needs a trusted system service credential: %q", name, tool.Description)
		}
	}
}

// TestRegisterAll_streamingPlatformAdminRPCsStayUnexposed: MCP cannot carry a
// server stream, so these have no tool on either listener.
func TestRegisterAll_streamingPlatformAdminRPCsStayUnexposed(t *testing.T) {
	for _, audience := range []protomcp.Audience{protomcp.AudienceOperator, protomcp.AudienceTenant} {
		tools := listRegisteredToolsWithAudience(t, audience)
		for _, name := range []string{
			"metering_platform_admin_export_usage",
			"notification_platform_admin_watch_notifications",
		} {
			if _, ok := tools[name]; ok {
				t.Errorf("streaming tool %q must not be registered for audience %v", name, audience)
			}
		}
	}
}

// TestRegisterAll_toolNamesFitTheClientLimit: a name over 64 characters is
// rejected by MCP clients, which would drop the whole listing.
func TestRegisterAll_toolNamesFitTheClientLimit(t *testing.T) {
	for name := range listRegisteredToolsWithAudience(t, protomcp.AudienceOperator) {
		if len(name) > maxToolNameLen {
			t.Errorf("tool name %q is %d characters, want at most %d", name, len(name), maxToolNameLen)
		}
	}
}
