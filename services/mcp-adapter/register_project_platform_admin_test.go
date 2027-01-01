package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated Project package for its side effects is what
	// makes ProjectPlatformAdminService's annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035), the same
	// way register_application_platform_admin_test.go confirms its service.
	_ "github.com/lon9/minerva/proto/paas/project/v1"
)

// TestRegisterAll_exposesProjectPlatformAdminReadOnlyToolsToOperatorsOnly
// guards ADR-0036: the deletion, state and cluster views span every Project,
// so a Tenant-facing listener must never expose them.
func TestRegisterAll_exposesProjectPlatformAdminReadOnlyToolsToOperatorsOnly(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	for _, name := range []string{
		"project_platform_admin_get_project_state",
		"project_platform_admin_get_project_organizations",
		"project_platform_admin_get_project_deletion",
		"project_platform_admin_list_project_deletions",
		"project_platform_admin_list_clusters",
		"project_platform_admin_list_firing_alerts",
	} {
		assertReadOnlyTool(t, operatorTools, name)
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
}

// TestRegisterAll_exposesProjectPlatformAdminMutatingToolsToOperatorsOnly
// covers the deletion-task re-drive and skip. Skip is destructive (it
// settles a task without its cleanup) so it must ask for confirmation.
func TestRegisterAll_exposesProjectPlatformAdminMutatingToolsToOperatorsOnly(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	assertDestructiveTool(t, operatorTools, "project_platform_admin_skip_project_deletion_task")
	if _, ok := tenantTools["project_platform_admin_skip_project_deletion_task"]; ok {
		t.Errorf("skip_project_deletion_task (operator_only) must not be registered for AudienceTenant")
	}

	const retry = "project_platform_admin_retry_project_deletion_task"
	if _, ok := operatorTools[retry]; !ok {
		t.Errorf("tool %q not registered for AudienceOperator", retry)
	}
	if _, ok := tenantTools[retry]; ok {
		t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", retry)
	}
}

// TestRegisterAll_exposesReserveQuotaToOperatorListenerOnly: ReserveQuota is
// trusted-system-service only (ADR-0097), but the Operator listener forwards
// the caller's own bearer token, so a trusted system service can use the tool
// there. It never reaches the Tenant listener.
func TestRegisterAll_exposesReserveQuotaToOperatorListenerOnly(t *testing.T) {
	const name = "project_platform_admin_reserve_quota"

	if _, ok := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)[name]; !ok {
		t.Errorf("tool %q not registered for AudienceOperator", name)
	}
	if _, ok := listRegisteredTools(t)[name]; ok {
		t.Errorf("tool %q must not be registered for AudienceTenant", name)
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_project_platform_admin(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"project_platform_admin_find_missing_resources",
	} {
		assertWriteTool(t, tools, name)
	}
}

// Changing a cluster moves where Projects are placed (ADR-0146), so each of the
// three tools asks for the cluster_id again, and none reaches tenants.
func TestRegisterAll_exposesClusterChangesAsConfirmedOperatorTools(t *testing.T) {
	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	for _, name := range []string{
		"project_platform_admin_set_cluster_state",
		"project_platform_admin_update_cluster_limits",
		"project_platform_admin_record_cluster_verification",
	} {
		assertDestructiveTool(t, operatorTools, name)
		if _, ok := tenantTools[name]; ok {
			t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", name)
		}
	}
}
