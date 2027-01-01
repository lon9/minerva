package mcpadapter

import (
	"encoding/json"
	"slices"
	"testing"
)

// TestWaitForResource_listsEveryServiceThatReportsAStatus pins which production
// Get tools wait_for_resource accepts. Config and Secret are absent on purpose:
// they are written synchronously, so there is nothing to wait for.
func TestWaitForResource_listsEveryServiceThatReportsAStatus(t *testing.T) {
	// Arrange
	tools := listRegisteredTools(t)
	wait, ok := tools["wait_for_resource"]
	if !ok {
		t.Fatal("wait_for_resource is not registered")
	}

	// Act
	raw, err := json.Marshal(wait.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties struct {
			Tool struct {
				Enum []string `json:"enum"`
			} `json:"tool"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}

	// Assert
	for _, want := range []string{"k_v_get_k_v_store", "database_get_database", "application_get_application"} {
		if !slices.Contains(schema.Properties.Tool.Enum, want) {
			t.Errorf("wait_for_resource does not accept %s; got %v", want, schema.Properties.Tool.Enum)
		}
	}
	for _, not := range []string{"config_get_config_revision", "secret_get_secret"} {
		if slices.Contains(schema.Properties.Tool.Enum, not) {
			t.Errorf("wait_for_resource accepts %s, which has no async state", not)
		}
	}
}
