package mcpadapter

import (
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	// Importing the generated KV package for its side effects is what makes KVService's
	// proto-annotated RPCs discoverable by protomcp.RegisterAll via protoregistry.GlobalFiles.
	_ "github.com/lon9/minerva/proto/paas/kv/v1"
)

func TestRegisterAll_exposesKVReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"k_v_get_k_v_store",
		"k_v_list_k_v_stores",
		"k_v_get_connection_info",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

// A KVStore keeps nothing on disk, so stop empties it, and the credential RPCs return or replace
// the password: all of them must make the user confirm before they run.
func TestRegisterAll_exposesKVSensitiveAndDestructiveTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"k_v_delete_k_v_store",
		"k_v_stop_k_v_store",
		"k_v_read_k_v_credentials",
		"k_v_rotate_k_v_credentials",
	} {
		assertDestructiveTool(t, tools, name)
	}
}

// IMP-33: non-destructive writes must not be annotated read-only.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_kv(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"k_v_create_k_v_store",
		"k_v_start_k_v_store",
		"k_v_update_k_v_store",
	} {
		assertWriteTool(t, tools, name)
	}
}
