package mcpadapter

import (
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	"testing"

	// Importing the generated Audit package for its side effects is what
	// makes AuditService's proto-annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles
	// (audit-log-implementation-todo.md Phase 8 "MCP tool annotation").
	_ "github.com/lon9/minerva/proto/paas/audit/v1"
)

func TestRegisterAll_exposesAuditReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"audit_list_audit_events",
		"audit_get_audit_event",
		"audit_get_retention_policy",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

// UpdateRetentionPolicy is not destructive: a retention_class change only
// affects future events, and the one operation that can lose data
// (archive_enabled true->false) is guarded server-side by the required
// confirm_archive_disable field, not by MCP elicitation (audit.proto,
// audit-log-design.md 7章).
func TestRegisterAll_doesNotExposeAuditIngestOrPlatformTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for name := range tools {
		if name == "audit_record_events" ||
			name == "audit_list_platform_audit_events" ||
			name == "audit_get_platform_audit_event" {
			t.Errorf("internal-only RPC exposed as MCP tool: %s", name)
		}
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_audit(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"audit_update_retention_policy",
	} {
		assertWriteTool(t, tools, name)
	}
}
