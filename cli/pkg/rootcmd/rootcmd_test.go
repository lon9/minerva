package rootcmd

import (
	"testing"
)

func TestNewRootCommand_RegistersExpectedSubcommands(t *testing.T) {
	// Arrange
	root := NewRootCommand("dev")

	// Act
	names := make(map[string]bool)
	for _, c := range root.Commands() {
		names[c.Name()] = true
	}

	// Assert
	for _, want := range []string{"version", "auth", "config", "iam", "projects", "audit", "notifications", "organizations", "applications", "builds", "repositories", "releases", "domains", "functions", "databases", "kv", "pubsub", "buckets", "workloads", "workspaces"} {
		if !names[want] {
			t.Errorf("NewRootCommand().Commands() missing %q, got %v", want, names)
		}
	}
	if root.Use != "minerva" {
		t.Errorf("root.Use = %q, want %q", root.Use, "minerva")
	}
}

// PX-13: resource commands are plural nouns and accept the singular as an
// alias, so `minerva project list` and `minerva projects list` both work.
func TestNewRootCommand_ResourceCommandsArePluralWithSingularAlias(t *testing.T) {
	// Arrange
	root := NewRootCommand("dev")
	wantAlias := map[string]string{
		"projects":        "project",
		"organizations":   "organization",
		"applications":    "application",
		"builds":          "build",
		"releases":        "release",
		"domains":         "domain",
		"functions":       "function",
		"databases":       "database",
		"buckets":         "bucket",
		"jobs":            "job",
		"git-credentials": "git-credential",
		"notifications":   "notification",
	}

	// Act / Assert
	for plural, singular := range wantAlias {
		cmd, _, err := root.Find([]string{plural})
		if err != nil || cmd == root || cmd.Name() != plural {
			t.Errorf("command %q not found: cmd=%v err=%v", plural, cmd.Name(), err)
			continue
		}
		byAlias, _, err := root.Find([]string{singular})
		if err != nil || byAlias != cmd {
			t.Errorf("singular %q does not resolve to %q (err=%v)", singular, plural, err)
		}
	}
	if cmd, _, _ := root.Find([]string{"project"}); cmd.Name() == "project" {
		t.Errorf("the canonical project command name must be plural")
	}
}
