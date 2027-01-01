package mcpadapter

import (
	"strings"
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated packages makes their annotated RPCs discoverable.
	_ "github.com/lon9/minerva/proto/paas/config/v1"
	_ "github.com/lon9/minerva/proto/paas/secret/v1"
)

func TestRegisterAll_exposesSecretMetadataTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{"secret_get_secret", "secret_list_secrets", "secret_list_secret_versions"} {
		assertReadOnlyTool(t, tools, name)
	}
	for _, name := range []string{"secret_delete_secret", "secret_disable_secret_version", "secret_destroy_secret_version"} {
		assertDestructiveTool(t, tools, name)
	}
	for _, name := range []string{"secret_create_secret", "secret_update_secret", "secret_restore_secret", "secret_enable_secret_version"} {
		assertWriteTool(t, tools, name)
	}
}

// A value must never pass through a language model: neither the RPC that returns
// one nor the one that takes one is a tool, for tenants or operators (ADR-0153).
func TestRegisterAll_neverExposesSecretValues(t *testing.T) {
	for _, audience := range []protomcp.Audience{protomcp.AudienceTenant, protomcp.AudienceOperator} {
		tools := listRegisteredToolsWithAudience(t, audience)
		secretTools := 0
		for name := range tools {
			if !strings.HasPrefix(name, "secret_") {
				continue
			}
			secretTools++
			if strings.Contains(name, "access") || strings.Contains(name, "add_secret_version") {
				t.Errorf("audience %v exposes %s", audience, name)
			}
		}
		if audience == protomcp.AudienceTenant && secretTools != 10 {
			t.Errorf("tenant secret tools = %d, want the 10 metadata RPCs", secretTools)
		}
	}
}

// A config may reference a secret by name: the value goes to config-admin and
// never comes back to the client (ADR-0156).
func TestRegisterAll_configToolCanReferenceSecrets(t *testing.T) {
	tool := listRegisteredTools(t)["config_create_config_revision"]
	schema, _ := tool.InputSchema.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	if _, ok := properties["secret_refs"]; !ok {
		t.Errorf("the input schema does not offer secret_refs: %v", tool.InputSchema)
	}
}
