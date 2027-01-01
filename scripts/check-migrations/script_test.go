// Package checkmigrations tests scripts/check-migrations-append-only.sh in throwaway git
// repositories: after the first release (a `v*` tag) an existing migration must never change.
package checkmigrations

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const script = "../check-migrations-append-only.sh"

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// repoWithMigration returns a repository with one committed migration; tag, when set, marks it.
func repoWithMigration(t *testing.T, tag string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "db/migrations/000001_a.up.sql", "create table a ();\n")
	write(t, dir, "db/auditch/migrations/000001_b.sql", "create table b ();\n")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	if tag != "" {
		git(t, dir, "tag", tag)
	}
	return dir
}

func run(t *testing.T, dir string) (string, error) {
	t.Helper()
	abs, _ := filepath.Abs(script)
	cmd := exec.Command("bash", abs)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "change")
}

func TestPassesBeforeTheFirstReleaseEvenWhenAMigrationChanges(t *testing.T) {
	dir := repoWithMigration(t, "")
	write(t, dir, "db/migrations/000001_a.up.sql", "create table a (id int);\n")
	commitAll(t, dir)

	out, err := run(t, dir)

	if err != nil || !strings.Contains(out, "no release tag") {
		t.Fatalf("want a pass that says there is no release tag, got err=%v\n%s", err, out)
	}
}

func TestPassesAfterTheReleaseWhenOnlyNewMigrationsAreAdded(t *testing.T) {
	dir := repoWithMigration(t, "v0.1.0")
	write(t, dir, "db/migrations/000002_c.up.sql", "create table c ();\n")
	commitAll(t, dir)

	if out, err := run(t, dir); err != nil {
		t.Fatalf("adding a migration must pass: %v\n%s", err, out)
	}
}

func TestFailsAfterTheReleaseWhenAnExistingMigrationIsEdited(t *testing.T) {
	dir := repoWithMigration(t, "v0.1.0")
	write(t, dir, "db/auditch/migrations/000001_b.sql", "create table b (id int);\n")
	commitAll(t, dir)

	out, err := run(t, dir)

	if err == nil || !strings.Contains(out, "db/auditch/migrations/000001_b.sql") {
		t.Fatalf("want a failure naming the edited file, got err=%v\n%s", err, out)
	}
}

func TestFailsAfterTheReleaseWhenAnExistingMigrationIsDeletedOrRenamed(t *testing.T) {
	dir := repoWithMigration(t, "v0.1.0")
	git(t, dir, "mv", "db/migrations/000001_a.up.sql", "db/migrations/000009_a.up.sql")
	commitAll(t, dir)

	out, err := run(t, dir)

	if err == nil || !strings.Contains(out, "000001_a.up.sql") {
		t.Fatalf("want a failure naming the renamed file, got err=%v\n%s", err, out)
	}
}

func TestFailsForAnUncommittedEditToo(t *testing.T) {
	dir := repoWithMigration(t, "v0.1.0")
	write(t, dir, "db/migrations/000001_a.up.sql", "drop table a;\n")

	if _, err := run(t, dir); err == nil {
		t.Fatal("a working-tree edit of a released migration must fail")
	}
}
