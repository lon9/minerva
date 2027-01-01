package main

import "testing"

func TestRootCmd_RegistersProjectCommand(t *testing.T) {
	// Arrange
	root := newRootCmd()

	// Act
	cmd, _, err := root.Find([]string{"project", "list"})

	// Assert
	if err != nil {
		t.Fatalf("Find(project list): %v", err)
	}
	if cmd.Use != "list" {
		t.Errorf("Find(project list).Use = %q, want list", cmd.Use)
	}
}
