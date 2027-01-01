package mcpadapter

import (
	"testing"

	// Importing the generated WorkloadObservability package for its side
	// effects is what makes its proto-annotated RPCs discoverable by
	// protomcp.RegisterAll via protoregistry.GlobalFiles
	// (workload-observability-implementation-todo.md Phase 7: "MCP: read系tool"
	// - this test is that confirmation, mirroring register_organization_test.go).
	_ "github.com/lon9/minerva/proto/paas/workloadobs/v1"
)

func TestRegisterAll_exposesWorkloadObservabilityMetricsAsReadOnlyTool(t *testing.T) {
	tools := listRegisteredTools(t)

	assertReadOnlyTool(t, tools, "workload_observability_get_workload_metrics")
}

func TestRegisterAll_exposesUnaryWorkloadLogsQueryAsReadOnlyTool(t *testing.T) {
	tools := listRegisteredTools(t)

	assertReadOnlyTool(t, tools, "workload_observability_query_workload_logs")
}

func TestRegisterAll_doesNotExposeStreamingWorkloadLogs(t *testing.T) {
	tools := listRegisteredTools(t)

	for name := range tools {
		if name == "workload_observability_get_workload_logs" {
			t.Fatalf("server-streaming GetWorkloadLogs must not be an MCP tool (protomcp supports unary RPCs only)")
		}
	}
}
