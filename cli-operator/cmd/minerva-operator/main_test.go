package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// TestDefaultCredentialsPath_EndsInMinervaOperatorCredentialsJSON pins
// minerva-operator's credentials.json to its own config dir, separate from
// the tenant CLI's "minerva" (docs/design/operator-cli-sdk-design.md 3-4 章).
func TestDefaultCredentialsPath_EndsInMinervaOperatorCredentialsJSON(t *testing.T) {
	// Act
	path, err := defaultCredentialsPath()

	// Assert
	if err != nil {
		t.Fatalf("defaultCredentialsPath: %v", err)
	}
	want := filepath.Join("minerva-operator", "credentials.json")
	if filepath.Base(filepath.Dir(path))+string(filepath.Separator)+filepath.Base(path) != want {
		t.Errorf("defaultCredentialsPath() = %q, want it to end in %q", path, want)
	}
}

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
	// Arrange: isolate config.DefaultConfigPathIn from the real
	// ~/.config/minerva-operator so this test never touches the host's
	// actual CLI config.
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

// TestRootCmd_RegistersAuthCommand pins that `minerva-operator auth` reuses
// cli/pkg/authcmd (docs/design/operator-cli-sdk-design.md 4 章): unlike
// TestRootCmd_RegistersConfigCommand this can't just Execute() a real
// subcommand without a network round-trip (login) or a saved credentials
// file (revoke), so it only checks the command tree is wired.
func TestRootCmd_RegistersAuthCommand(t *testing.T) {
	// Arrange
	root := newRootCmd()

	// Act
	cmd, _, err := root.Find([]string{"auth", "login"})

	// Assert
	if err != nil {
		t.Fatalf("Find(auth login): %v", err)
	}
	if cmd.Use != "login" {
		t.Errorf("found command Use = %q, want %q", cmd.Use, "login")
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
