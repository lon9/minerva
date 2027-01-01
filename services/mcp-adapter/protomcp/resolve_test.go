package protomcp

import (
	"encoding/json"
	"testing"

	"google.golang.org/protobuf/reflect/protoregistry"
)

func TestResolveTools_matchesRegisterAllForAudienceTenant(t *testing.T) {
	// Arrange & Act
	tools, err := ResolveTools(protoregistry.GlobalFiles, AudienceTenant)
	if err != nil {
		t.Fatalf("ResolveTools: %v", err)
	}
	byName := make(map[string]ToolDescriptor, len(tools))
	for _, td := range tools {
		byName[td.Name] = td
	}

	// Assert: same opt-in/exclude/name_override/audience rules
	// TestRegisterAll_registersOnlyOptedInNonExcludedRPCsWithCorrectAnnotations
	// and TestRegisterAll_audienceTenantExcludesOperatorOnlyTools exercise via
	// RegisterAll - ResolveTools must agree with RegisterAll's registered set.
	for _, name := range []string{"widget_internal_widget_op", "widget_unannotated_op", "widget_operator_widget_op"} {
		if _, ok := byName[name]; ok {
			t.Errorf("ResolveTools(AudienceTenant) must not include %q", name)
		}
	}

	get, ok := byName["widget_get_widget"]
	if !ok {
		t.Fatal(`ResolveTools(AudienceTenant) missing "widget_get_widget"`)
	}
	if get.Destructive {
		t.Errorf("widget_get_widget.Destructive = true, want false")
	}
	if get.OperatorOnly {
		t.Errorf("widget_get_widget.OperatorOnly = true, want false")
	}
	// The description must be the real, human-authored text from
	// (paas.mcp.v1.tool).description - not a fallback to the RPC's raw
	// proto FullName (the gap prompt-audit 2026-09-24 found: every MCP tool
	// was described only by its fully-qualified method name, giving the
	// calling LLM no usage guidance at all).
	const wantDescription = "Fetches a single widget by its widget_id. Returns an error if no widget with that id exists."
	if get.Description != wantDescription {
		t.Errorf("widget_get_widget.Description = %q, want %q", get.Description, wantDescription)
	}
	if get.Description == "protomcptest.v1.WidgetService.GetWidget" {
		t.Error("widget_get_widget.Description must not fall back to the RPC's FullName")
	}
	var schema map[string]any
	if err := json.Unmarshal(get.InputSchema, &schema); err != nil {
		t.Fatalf("widget_get_widget.InputSchema is not valid JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Errorf("widget_get_widget.InputSchema[\"type\"] = %v, want \"object\"", schema["type"])
	}

	del, ok := byName["widget_delete_widget"]
	if !ok {
		t.Fatal(`ResolveTools(AudienceTenant) missing "widget_delete_widget"`)
	}
	if !del.Destructive {
		t.Errorf("widget_delete_widget.Destructive = false, want true")
	}

	if _, ok := byName["widget_create"]; !ok {
		t.Error(`ResolveTools(AudienceTenant) missing name_override tool "widget_create"`)
	}
}

func TestResolveTools_audienceOperatorIncludesOperatorOnlyTools(t *testing.T) {
	// Arrange & Act
	tools, err := ResolveTools(protoregistry.GlobalFiles, AudienceOperator)
	if err != nil {
		t.Fatalf("ResolveTools: %v", err)
	}
	byName := make(map[string]ToolDescriptor, len(tools))
	for _, td := range tools {
		byName[td.Name] = td
	}

	// Assert
	op, ok := byName["widget_operator_widget_op"]
	if !ok {
		t.Fatal(`ResolveTools(AudienceOperator) missing "widget_operator_widget_op"`)
	}
	if !op.OperatorOnly {
		t.Errorf("widget_operator_widget_op.OperatorOnly = false, want true")
	}
}

func TestResolveTools_returnsToolsSortedByName(t *testing.T) {
	// Arrange & Act: protoregistry.Files.RangeFiles' iteration order is
	// unspecified (docs/todo/docs-portal-implementation-todo.md Phase 7's
	// docs-drift CI check needs make docs to be reproducible run-to-run, so
	// mcp-docgen's output can't depend on that order).
	tools, err := ResolveTools(protoregistry.GlobalFiles, AudienceOperator)
	if err != nil {
		t.Fatalf("ResolveTools: %v", err)
	}

	// Assert
	for i := 1; i < len(tools); i++ {
		if tools[i-1].Name > tools[i].Name {
			t.Fatalf("tools not sorted by name: %q came before %q", tools[i-1].Name, tools[i].Name)
		}
	}
}

func TestResolveTools_detectsDuplicateToolNameAcrossServices(t *testing.T) {
	// Arrange
	files := buildCollidingRegistry(t)

	// Act
	_, err := ResolveTools(files, AudienceTenant)

	// Assert
	if err == nil {
		t.Fatal("expected a name collision across services to be rejected")
	}
}
