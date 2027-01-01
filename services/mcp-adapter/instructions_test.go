package mcpadapter

import (
	"regexp"
	"strings"
	"testing"

	"github.com/lon9/minerva/services/mcp-adapter/protomcp"
)

// A tool name the instructions mention: a service prefix and a verb.
var instructionToolName = regexp.MustCompile(`\b(?:project|build|release|application|job|function|config|database|kv|storage|secret|pub_sub|workload_observability|wait)_(?:get|list|create|promote|trigger|query|run|for)[a-z_]*`)

func TestInstructions_NameOnlyRegisteredTools(t *testing.T) {
	// Arrange
	registered := listRegisteredToolsWithAudience(t, protomcp.AudienceTenant)

	// Act
	names := instructionToolName.FindAllString(Instructions(protomcp.AudienceTenant), -1)

	// Assert
	if len(names) == 0 {
		t.Fatal("instructions name no tool")
	}
	for _, name := range names {
		if _, ok := registered[name]; !ok {
			t.Errorf("instructions name %q, which is not a registered tool", name)
		}
	}
}

func TestInstructions_NoneForOperator(t *testing.T) {
	if got := Instructions(protomcp.AudienceOperator); got != "" {
		t.Errorf("operator instructions = %q, want none", got)
	}
}

func TestInstructions_PointToPreparedWorkspaceImages(t *testing.T) {
	// Arrange: the platform's workspace images carry no compiler, so an agent that
	// needs one must be told where the Project's prepared images are listed.
	registered := listRegisteredToolsWithAudience(t, protomcp.AudienceTenant)
	wanted := []string{"registry_list_repositories", "registry_list_tags"}

	// Act
	text := Instructions(protomcp.AudienceTenant)

	// Assert
	for _, name := range wanted {
		if _, ok := registered[name]; !ok {
			t.Fatalf("%s is not a registered tool", name)
		}
		if !strings.Contains(text, name) {
			t.Errorf("instructions do not mention %s for finding a prepared workspace image", name)
		}
	}
}
