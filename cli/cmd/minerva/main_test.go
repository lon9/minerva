package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionCommand_PrintsVersion(t *testing.T) {
	// Arrange
	root := newRootCmd()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetArgs([]string{"version"})

	// Act
	err := root.Execute()

	// Assert
	if err != nil {
		t.Fatalf("Execute() returned error: %v", err)
	}
	if got := strings.TrimSpace(buf.String()); got != version {
		t.Errorf("version output = %q, want %q", got, version)
	}
}

func TestRootCmd_RegistersConfigCommand(t *testing.T) {
	// Arrange: isolate config.DefaultConfigPath from the real
	// ~/.config/minerva so this test never touches the host's actual CLI
	// config.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := newRootCmd()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"config", "profiles", "list"})

	// Act
	err := root.Execute()

	// Assert
	if err != nil {
		t.Fatalf("Execute(config profiles list): %v\noutput:\n%s", err, buf.String())
	}
}

func TestRootCmd_UnknownSubcommandFails(t *testing.T) {
	// Arrange
	root := newRootCmd()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"no-such-command"})

	// Act
	err := root.Execute()

	// Assert
	if err == nil {
		t.Fatal("Execute() with unknown subcommand: want error, got nil")
	}
}
