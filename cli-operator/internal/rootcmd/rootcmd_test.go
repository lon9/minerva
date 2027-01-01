package rootcmd

import "testing"

func TestNewRootCommand_RegistersExpectedSubcommands(t *testing.T) {
	// Arrange
	root := NewRootCommand("dev")

	// Act
	names := make(map[string]bool)
	for _, c := range root.Commands() {
		names[c.Name()] = true
	}

	// Assert
	for _, want := range []string{"version", "auth", "config", "bootstrap", "service-accounts", "trusted-system-services", "operators", "orphaned-resources"} {
		if !names[want] {
			t.Errorf("NewRootCommand().Commands() missing %q, got %v", want, names)
		}
	}
	if root.Use != "minerva-operator" {
		t.Errorf("root.Use = %q, want %q", root.Use, "minerva-operator")
	}
}
