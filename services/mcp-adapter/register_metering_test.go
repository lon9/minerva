package mcpadapter

import (
	"testing"

	// Importing the generated Metering package for its side effects is what
	// makes its proto-annotated RPCs discoverable by protomcp.RegisterAll via
	// protoregistry.GlobalFiles (metering-service-implementation-todo.md Phase
	// 5: "MCP annotation（読み取り専用）" - this test is that confirmation,
	// mirroring register_workloadobs_test.go).
	_ "github.com/lon9/minerva/proto/paas/metering/v1"
)

func TestRegisterAll_exposesMeteringReadsAsReadOnlyTools(t *testing.T) {
	tools := listRegisteredTools(t)

	assertReadOnlyTool(t, tools, "metering_get_project_usage")
	assertReadOnlyTool(t, tools, "metering_list_meters")
}
