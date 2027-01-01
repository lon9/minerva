package main

import (
	"bytes"
	"testing"
)

func TestRootCmd_RegistersIAMCommand(t *testing.T) {
	// Arrange
	root := newRootCmd()

	// Act
	cmd, _, err := root.Find([]string{"iam", "whoami"})

	// Assert
	if err != nil {
		t.Fatalf("Find(iam whoami): %v", err)
	}
	if cmd.Use != "whoami" {
		t.Errorf("Find(iam whoami).Use = %q, want whoami", cmd.Use)
	}
}

func TestRootCmd_RegistersGlobalOutputAndVerboseFlags(t *testing.T) {
	// Arrange
	root := newRootCmd()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"--output", "json", "--verbose", "version"})

	// Act
	err := root.Execute()

	// Assert
	if err != nil {
		t.Fatalf("Execute() with global --output/--verbose flags: %v\noutput:\n%s", err, buf.String())
	}
}

func TestRootCmd_RegistersProfileFlag(t *testing.T) {
	// Arrange
	root := newRootCmd()

	// Act
	err := root.ParseFlags([]string{"--profile", "other", "iam", "whoami"})

	// Assert
	if err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}
	got, err := root.Flags().GetString("profile")
	if err != nil {
		t.Fatalf("GetString(profile): %v", err)
	}
	if got != "other" {
		t.Errorf("--profile flag value = %q, want %q", got, "other")
	}
}
