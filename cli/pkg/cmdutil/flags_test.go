package cmdutil_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spf13/cobra"

	"github.com/lon9/minerva/cli/pkg/cmdutil"
	"github.com/lon9/minerva/cli/pkg/config"
)

func newFlaggedCommand(t *testing.T) *cobra.Command {
	t.Helper()
	cmd := &cobra.Command{Use: "x"}
	cmd.Flags().StringP(cmdutil.FlagOutput, "o", "", "")
	cmd.Flags().Bool(cmdutil.FlagVerbose, false, "")
	return cmd
}

func TestOutputFormat_DefaultsToTable(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)

	// Act
	got, err := cmdutil.OutputFormat(cmd)

	// Assert
	if err != nil {
		t.Fatalf("OutputFormat: %v", err)
	}
	if got != cmdutil.FormatTable {
		t.Errorf("OutputFormat() = %q, want table", got)
	}
}

func TestOutputFormat_ReadsFlagValue(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)
	if err := cmd.Flags().Set(cmdutil.FlagOutput, "json"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Act
	got, err := cmdutil.OutputFormat(cmd)

	// Assert
	if err != nil {
		t.Fatalf("OutputFormat: %v", err)
	}
	if got != cmdutil.FormatJSON {
		t.Errorf("OutputFormat() = %q, want json", got)
	}
}

func TestOutputFormat_UnknownValueReturnsError(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)
	if err := cmd.Flags().Set(cmdutil.FlagOutput, "xml"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Act
	_, err := cmdutil.OutputFormat(cmd)

	// Assert
	if err == nil {
		t.Fatal("OutputFormat() with an unknown --output value: want error, got nil")
	}
}

func TestVerbose_DefaultsToFalse(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)

	// Act & Assert
	if cmdutil.Verbose(cmd) {
		t.Error("Verbose() = true, want false by default")
	}
}

func TestVerbose_ReadsFlagValue(t *testing.T) {
	// Arrange
	cmd := newFlaggedCommand(t)
	if err := cmd.Flags().Set(cmdutil.FlagVerbose, "true"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	// Act & Assert
	if !cmdutil.Verbose(cmd) {
		t.Error("Verbose() = false, want true after --verbose")
	}
}

func TestParseEnvPairs(t *testing.T) {
	got, err := cmdutil.ParseEnvPairs([]string{"A=1", "B=x=y", "C="})
	if err != nil {
		t.Fatal(err)
	}
	want := []cmdutil.EnvPair{{"A", "1"}, {"B", "x=y"}, {"C", ""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	for _, bad := range []string{"NOEQUALS", "=v"} {
		if _, err := cmdutil.ParseEnvPairs([]string{bad}); err == nil {
			t.Errorf("cmdutil.ParseEnvPairs(%q) should fail", bad)
		}
	}
}

func noProfileFactory() *cmdutil.Factory {
	return &cmdutil.Factory{ConfigPath: func() (string, error) { return "", errors.New("no config") }}
}

func TestAddScopeFlagsFallBackToTheProfileDefaultScope(t *testing.T) {
	// Arrange
	path := filepath.Join(t.TempDir(), "config.yaml")
	store := &config.Store{Path: path}
	_ = store.CreateProfile("dev", config.Profile{
		Endpoint:    "gw:443",
		Project:     "11111111-1111-1111-1111-111111111111",
		Environment: "22222222-2222-2222-2222-222222222222",
	})
	f := &cmdutil.Factory{
		ConfigPath:      func() (string, error) { return path, nil },
		CredentialsPath: func() (string, error) { return filepath.Join(t.TempDir(), "c.json"), nil },
	}
	var project, environment string
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	cmdutil.AddScopeFlags(cmd, f, &project, &environment)
	cmd.SetArgs(nil)

	// Act
	err := cmd.Execute()

	// Assert
	if err != nil || project != "11111111-1111-1111-1111-111111111111" || environment != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("err=%v project=%q environment=%q", err, project, environment)
	}
}

func TestAddScopeFlagsRequiresProjectAndEnvironment(t *testing.T) {
	var project, environment string
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	cmdutil.AddScopeFlags(cmd, noProfileFactory(), &project, &environment)
	cmd.SetArgs([]string{"--project", "p"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if err := cmd.Execute(); err == nil {
		t.Fatal("missing --environment should fail")
	}
	cmd.SetArgs([]string{"--project", "p", "--environment", "e"})
	if err := cmd.Execute(); err != nil || project != "p" || environment != "e" {
		t.Fatalf("err=%v project=%q environment=%q", err, project, environment)
	}
}

func TestAddOptionalEnvironmentFlagLeavesAnOmittedValueEmpty(t *testing.T) {
	// Arrange
	var project, environment string
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	cmdutil.AddProjectFlag(cmd, noProfileFactory(), &project)
	cmdutil.AddOptionalEnvironmentFlag(cmd, noProfileFactory(), &project, &environment, "only this Environment")
	cmd.SetArgs([]string{"--project", "11111111-1111-1111-1111-111111111111"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true

	// Act
	err := cmd.Execute()

	// Assert
	if err != nil || environment != "" {
		t.Fatalf("err=%v environment=%q, want it left empty", err, environment)
	}
}

func TestAddOptionalEnvironmentFlagKeepsAnIDWithoutALookup(t *testing.T) {
	// Arrange
	var project, environment string
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	cmdutil.AddProjectFlag(cmd, noProfileFactory(), &project)
	cmdutil.AddOptionalEnvironmentFlag(cmd, noProfileFactory(), &project, &environment, "only this Environment")
	cmd.SetArgs([]string{"--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true

	// Act
	err := cmd.Execute()

	// Assert
	if err != nil || environment != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("err=%v environment=%q", err, environment)
	}
}

func TestAddOptionalProjectFlagLeavesAnOmittedValueEmpty(t *testing.T) {
	// Arrange
	var project string
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	cmdutil.AddOptionalProjectFlag(cmd, noProfileFactory(), &project, "also include this Project")
	cmd.SetArgs(nil)
	cmd.SilenceErrors, cmd.SilenceUsage = true, true

	// Act
	err := cmd.Execute()

	// Assert
	if err != nil || project != "" {
		t.Fatalf("err=%v project=%q, want it left empty", err, project)
	}
}

func TestAddOptionalProjectFlagKeepsAnIDWithoutALookup(t *testing.T) {
	// Arrange
	var project string
	cmd := &cobra.Command{Use: "x", RunE: func(*cobra.Command, []string) error { return nil }}
	cmdutil.AddOptionalProjectFlag(cmd, noProfileFactory(), &project, "also include this Project")
	cmd.SetArgs([]string{"--project", "11111111-1111-1111-1111-111111111111"})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true

	// Act
	err := cmd.Execute()

	// Assert
	if err != nil || project != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("err=%v project=%q", err, project)
	}
}
