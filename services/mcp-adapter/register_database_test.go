package mcpadapter

import (
	"github.com/lon9/minerva/services/mcp-adapter/protomcp"

	"testing"

	// Importing the generated Database package for its side effects is what
	// makes DatabaseService's proto-annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles, mirroring
	// register_function_test.go's precedent.
	_ "github.com/lon9/minerva/proto/paas/database/v1"
)

func TestRegisterAll_exposesDatabaseReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"database_get_database",
		"database_list_databases",
		"database_get_connection_info",
		"database_list_backups",
		"database_list_restore_points",
	} {
		assertReadOnlyTool(t, tools, name)
	}
}

// The password-returning and password-replacing RPCs are sensitive operations: they must make
// the user confirm in the client before they run, like a destructive call does.
func TestRegisterAll_exposesDatabaseSensitiveAndDestructiveTools(t *testing.T) {
	tools := listRegisteredTools(t)

	for _, name := range []string{
		"database_delete_database",
		"database_read_database_credentials",
		"database_rotate_database_credentials",
	} {
		assertDestructiveTool(t, tools, name)
	}
}

func TestRegisterAll_doesNotExposeDatabasePlatformAdminToTenants(t *testing.T) {
	tools := listRegisteredTools(t)

	for name := range tools {
		if name == "database_platform_admin_list_databases_across_projects" || name == "database_platform_admin_force_stop_database" {
			t.Errorf("tenant audience exposes platform-internal tool %q", name)
		}
	}
}

// IMP-33: non-destructive writes (and reads outside the Get/List/Query/Peek
// naming convention) must not be annotated read-only, or clients may run
// them without confirmation.
func TestRegisterAll_nonDestructiveWritesAreNotReadOnly_database(t *testing.T) {
	tools := listRegisteredToolsWithAudience(t, protomcp.AudienceOperator)

	for _, name := range []string{
		"database_create_database",
		"database_start_database",
		"database_stop_database",
		"database_trigger_backup",
		"database_update_database",
	} {
		assertWriteTool(t, tools, name)
	}
}
