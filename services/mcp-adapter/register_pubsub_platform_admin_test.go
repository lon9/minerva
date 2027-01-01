package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated Pub/Sub package for its side effects makes
	// PubSubPlatformAdminService's annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles (ADR-0035).
	_ "github.com/lon9/minerva/proto/paas/pubsub/v1"
)

// TestRegisterAll_exposesPubSubListAllAccountsToOperatorsOnly guards ADR-0127
// and ADR-0036: ListAllAccounts is the read-only cross-Project view Operators
// may call, and must never reach the Tenant listener. SuspendAccount and
// ResumeAccount are trusted-system-service-only on the server, but the
// Operator listener forwards the caller's own bearer token, so a trusted
// system service can use them there (suspend is confirmed); neither reaches
// the Tenant listener.
func TestRegisterAll_exposesPubSubListAllAccountsToOperatorsOnly(t *testing.T) {
	const listName = "pub_sub_platform_admin_list_all_accounts"

	operatorTools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)
	tenantTools := listRegisteredTools(t)

	assertReadOnlyTool(t, operatorTools, listName)
	if _, ok := tenantTools[listName]; ok {
		t.Errorf("tool %q (operator_only) must not be registered for AudienceTenant", listName)
	}
	for _, name := range []string{
		"pub_sub_platform_admin_suspend_account",
		"pub_sub_platform_admin_resume_account",
	} {
		if _, ok := operatorTools[name]; !ok {
			t.Errorf("trusted-system-service-only tool %q not registered for AudienceOperator", name)
		}
		if _, ok := tenantTools[name]; ok {
			t.Errorf("trusted-system-service-only tool %q must not be registered for AudienceTenant", name)
		}
	}
}
