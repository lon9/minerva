package mcpadapter

import (
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	"strings"
	"testing"

	// Importing the generated AI package for its side effects is what makes its
	// proto-annotated RPCs discoverable by protomcp.RegisterAll via
	// protoregistry.GlobalFiles (ai-service-implementation-todo.md Phase 6).
	_ "github.com/lon9/minerva/proto/paas/ai/v1"
)

func TestRegisterAll_exposesAnalyzeFailureAndEffectiveCredentialAsReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	assertReadOnlyTool(t, tools, "ai_get_effective_ai_credential")
}

func TestRegisterAll_doesNotExposeCredentialManagementAsTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for name := range tools {
		if strings.HasPrefix(name, "ai_") && strings.Contains(name, "credential") && name != "ai_get_effective_ai_credential" {
			t.Errorf("tool %q exposes AI credential management; key management is human-only", name)
		}
		if strings.Contains(name, "operator_ai_credential") {
			t.Errorf("tool %q exposes the operator AI credential service", name)
		}
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_ai(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"ai_analyze_failure",
	} {
		assertWriteTool(t, tools, name)
	}
}
