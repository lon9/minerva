package gitrepo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/pathmatch"
)

// imported runs the workspace's commands after change and takes the result back.
func (f fixture) imported(t *testing.T, base Base, change func(dir string)) Result {
	t.Helper()
	f.workspace(t, base, change)
	result, err := f.store.Import(context.Background(), taskID, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(result.Close)
	return result
}

func TestSquashMakesOneCommitOfTheFinalContent(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "secret.txt"), "added then removed\n", 0o644)
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "--quiet", "-m", "Fixes #1")
		git(t, dir, "rm", "--quiet", "secret.txt")
		write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644)
		git(t, dir, "commit", "--quiet", "-am", "again")
	})
	removed := git(t, result.Dir, "rev-parse", result.Commit+"~1:secret.txt")

	commit, err := f.store.Squash(context.Background(), result, base, "the title", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}

	got := git(t, result.Dir, "log", "-1", "--format=%P|%an <%ae>|%cn|%s", commit.ID)
	want := base.Commit + "|agent-orchestrator <agent@example.invalid>|agent-orchestrator|the title"
	if got != want {
		t.Errorf("commit = %q, want %q", got, want)
	}
	if content := git(t, result.Dir, "show", commit.ID+":a.txt"); content != "changed" {
		t.Errorf("a.txt = %q", content)
	}

	// Only what the one commit holds reaches the remote.
	if _, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, "run1"); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", f.upstream, "cat-file", "-e", removed)
	cmd.Env = hermetic()
	if cmd.Run() == nil {
		t.Error("a file the agent removed was sent")
	}
}

func TestSquashRefuses(t *testing.T) {
	tests := map[string]func(t *testing.T, dir string){
		"a new workflow": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".github", "workflows", "x.yml"), "on: push\n", 0o644)
		},
		"a new file under .github": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".github", "CODEOWNERS"), "* @someone\n", 0o644)
		},
		".github as another system reads it": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".github.", "workflows", "x.yml"), "on: push\n", 0o644)
		},
		"a removed workflow": func(t *testing.T, dir string) {
			git(t, dir, "rm", "--quiet", ".github/workflows/ci.yml")
		},
		".github in another case": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".GitHub", "x"), "x", 0o644)
		},
		"the settings of the orchestrator": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".agent-orchestrator.yaml"), "checks: []\n", 0o644)
		},
		"the settings of the orchestrator in another case": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".Agent-Orchestrator.yaml"), "checks: []\n", 0o644)
		},
		"a symbolic link": func(t *testing.T, dir string) {
			if err := os.Symlink("../../etc/passwd", filepath.Join(dir, "link")); err != nil {
				t.Fatal(err)
			}
		},
		"a submodule": func(t *testing.T, dir string) {
			git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+git(t, dir, "rev-parse", "HEAD")+",sub")
			git(t, dir, "commit", "--quiet", "-m", "submodule")
			// git add -A, which publishing runs, keeps a gitlink whose directory exists.
			if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a .gitmodules file": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "d", ".gitmodules"), "x", 0o644)
		},
		"too many files": func(t *testing.T, dir string) {
			for i := range MaxChangedFiles + 1 {
				write(t, filepath.Join(dir, "many", fmt.Sprint(i)), "x", 0o644)
			}
		},
		"a file that is too large": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "big"), strings.Repeat("x", MaxFileBytes+1), 0o644)
		},
		"too much in total": func(t *testing.T, dir string) {
			for i := range MaxTotalBytes/MaxFileBytes + 1 {
				// Different contents, so that each is a blob of its own.
				write(t, filepath.Join(dir, fmt.Sprint(i)), fmt.Sprint(i)+strings.Repeat("x", MaxFileBytes-8), 0o644)
			}
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			write(t, filepath.Join(f.upstream, ".github", "workflows", "ci.yml"), "on: push\n", 0o644)
			git(t, f.upstream, "add", "-A")
			git(t, f.upstream, "commit", "--quiet", "-m", "ci")
			base := f.sync(t)
			result := f.imported(t, base, func(dir string) { change(t, dir) })

			_, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{})

			if !errors.Is(err, ErrRefused) {
				t.Errorf("err = %v, want ErrRefused", err)
			}
		})
	}
}

// The settings of AI coding tools are instructions or commands on the machine of whoever opens the
// repository next, so a run never changes them.
func TestSquashRefusesAIToolSettings(t *testing.T) {
	added := func(name string) func(t *testing.T, dir string) {
		return func(t *testing.T, dir string) { write(t, filepath.Join(dir, name), "x", 0o644) }
	}
	tests := map[string]func(t *testing.T, dir string){
		"changed": added("AGENTS.md"),
		"removed": func(t *testing.T, dir string) { git(t, dir, "rm", "--quiet", "AGENTS.md") },
		"moved away": func(t *testing.T, dir string) {
			git(t, dir, "mv", "AGENTS.md", "notes.md")
		},
		"moved into place": func(t *testing.T, dir string) {
			git(t, dir, "mv", "a.txt", "GEMINI.md")
		},
		"a directory replaced by a file": added(".claude"),
	}
	for _, name := range []string{
		"CLAUDE.md", "CLAUDE.local.md", "GEMINI.md", ".claude/settings.json", ".agents/skills/x/SKILL.md",
		".codex/config.toml", ".gemini/settings.json", ".cursor/rules/x.mdc", ".cursorrules", ".mcp.json",
		"services/x/AGENTS.md", "web/.claude/settings.json", "Agents.MD", ".Claude/settings.json",
		// Other systems take these for the same names.
		"AGENT\u017f.md", ".cur\u017for/rules/x.mdc", "CLAUDE.md.", ".claude /settings.json", "CLAUDE\u200d.md",
	} {
		tests["added "+name] = added(name)
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			write(t, filepath.Join(f.upstream, "AGENTS.md"), "be careful\n", 0o644)
			git(t, f.upstream, "add", "-A")
			git(t, f.upstream, "commit", "--quiet", "-m", "instructions")
			base := f.sync(t)
			result := f.imported(t, base, func(dir string) { change(t, dir) })

			_, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{})

			if !errors.Is(err, ErrRefused) {
				t.Errorf("err = %v, want ErrRefused", err)
			}
		})
	}
}

func TestSquashAllowsNamesThatOnlyLookLikeAIToolSettings(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		for _, name := range []string{"claude.go", "claude/x.go", "docs/agents.md.txt", ".claude-x/y", "my.mcp.json"} {
			write(t, filepath.Join(dir, name), "x", 0o644)
		}
	})

	if _, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{}); err != nil {
		t.Errorf("err = %v", err)
	}
}

// A tree can hold names that no checkout would make.
func TestSquashRefusesNamesGitItselfRefusesToAdd(t *testing.T) {
	for _, name := range []string{".git", ".GIT", "..", "."} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			base := f.sync(t)
			result := f.imported(t, base, func(dir string) {
				write(t, filepath.Join(dir, "x"), "x", 0o644)
			})
			blob := git(t, result.Dir, "rev-parse", result.Commit+":x")
			cmd := exec.Command("git", "--git-dir", result.Dir, "mktree")
			cmd.Env = hermetic()
			cmd.Stdin = strings.NewReader("100644 blob " + blob + "\t" + name + "\n")
			tree, err := cmd.Output()
			if err != nil {
				t.Skipf("git does not make such a tree: %v", err)
			}
			result.Commit = git(t, result.Dir, "commit-tree", "-p", base.Commit, "-m", "x", strings.TrimSpace(string(tree)))

			if _, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{}); !errors.Is(err, ErrRefused) {
				t.Errorf("err = %v, want ErrRefused", err)
			}
		})
	}
}

func TestSquashAllowsAChangeAtTheLimits(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "big"), strings.Repeat("x", MaxFileBytes), 0o755)
		for i := range MaxChangedFiles - 1 {
			write(t, filepath.Join(dir, "many", fmt.Sprint(i)), "x", 0o644)
		}
	})

	if _, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{}); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestSquashReportsCommitsThatChangeNothing(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644)
		git(t, dir, "commit", "--quiet", "-am", "change")
		git(t, dir, "revert", "--no-edit", "HEAD")
	})

	if _, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{}); !errors.Is(err, ErrNoChanges) {
		t.Errorf("err = %v, want ErrNoChanges", err)
	}
}

func TestPushMakesOnlyAnAgentBranch(t *testing.T) {
	f := newFixture(t)
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "a.txt"), "changed\n", 0o644)
	})
	commit, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}

	branch, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, "run1")

	if err != nil || branch != "agent/run1" {
		t.Fatalf("branch = %q, err = %v", branch, err)
	}
	if got := git(t, f.upstream, "rev-parse", "refs/heads/agent/run1"); got != commit.ID {
		t.Errorf("agent branch = %s, want %s", got, commit.ID)
	}
	if got := git(t, f.upstream, "rev-parse", "refs/heads/trunk"); got != base.Commit {
		t.Errorf("the default branch moved to %s", got)
	}

	// An existing branch is never overwritten.
	other := git(t, result.Dir, "commit-tree", "-p", base.Commit, "-m", "other", commit.ID+"^{tree}")
	if _, err := f.store.Push(context.Background(), result, f.remote, base, other, "run1"); err == nil {
		t.Error("an existing branch was overwritten")
	}
	for _, id := range []string{"", "../trunk", "a b", "x:refs/heads/trunk", "-f"} {
		if _, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, id); err == nil {
			t.Errorf("run id %q was accepted", id)
		}
	}
}

// The default branch moves while the agent works. The push must still send only what is new, not
// the history behind the base.
func TestPushSendsOnlyWhatIsNewAfterTheBranchMoved(t *testing.T) {
	const history = 30
	f := newFixture(t)
	for i := range history {
		write(t, filepath.Join(f.upstream, "a.txt"), fmt.Sprint(i), 0o644)
		git(t, f.upstream, "commit", "--quiet", "-am", "history")
	}
	base := f.sync(t)
	result := f.imported(t, base, func(dir string) {
		write(t, filepath.Join(dir, "new.txt"), "by the agent\n", 0o644)
	})
	commit, err := f.store.Squash(context.Background(), result, base, "title", pathmatch.Set{})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.upstream, "other.txt"), "by someone else\n", 0o644)
	git(t, f.upstream, "add", "-A")
	git(t, f.upstream, "commit", "--quiet", "-m", "moved")
	// Keep what is received as a pack, so that it can be counted.
	git(t, f.upstream, "config", "receive.unpackLimit", "1")

	if _, err := f.store.Push(context.Background(), result, f.remote, base, commit.ID, "run1"); err != nil {
		t.Fatal(err)
	}

	packs, err := filepath.Glob(filepath.Join(f.upstream, ".git", "objects", "pack", "*.idx"))
	if err != nil || len(packs) != 1 {
		t.Fatalf("packs = %v, err = %v", packs, err)
	}
	sent := 0
	for line := range strings.Lines(git(t, f.upstream, "verify-pack", "-v", packs[0])) {
		if fields := strings.Fields(line); len(fields) > 1 && (fields[1] == "commit" || fields[1] == "tree" || fields[1] == "blob") {
			sent++
		}
	}
	// The commit, its tree and the new file.
	if sent > 5 {
		t.Errorf("%d objects were sent", sent)
	}
}
