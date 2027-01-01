package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
)

// commitFiles adds files to the repository the pipeline works on.
func commitFiles(t *testing.T, p *pipeline, files map[string]string) {
	t.Helper()
	origin := hostOf(p).remote.URL
	for name, content := range files {
		put(t, filepath.Join(origin, name), content)
	}
	shell(t, origin, "git", "add", "-A")
	shell(t, origin, "git", "commit", "--quiet", "-m", "files")
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func configured(text string) map[string]string { return map[string]string{repoconfig.FileName: text} }

// writes makes the agent leave these contents of fixed.txt, one per call of finish.
func writes(t *testing.T, platform *fakePlatform, contents ...string) {
	n := 0
	platform.change = func(dir string) {
		put(t, filepath.Join(dir, "fixed.txt"), contents[min(n, len(contents)-1)])
		n++
	}
}

func nothingPublished(t *testing.T, p *pipeline) {
	t.Helper()
	if got := branches(t, p); got != "main" || len(hostOf(p).opened) != 0 {
		t.Errorf("branches = %q, pull requests = %d", got, len(hostOf(p).opened))
	}
}

const needsGood = `
checks:
  - {name: content, run: 'cat fixed.txt; grep -q good fixed.txt'}
  - {name: docs, run: 'false', paths: ["docs/**"]}
`

func TestTheAgentCorrectsWhatAChecksFinds(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes, reply("finish", `{"title":"Fix all","summary":"Done"}`)}}
	p, platform, _ := newPipeline(t, model)
	commitFiles(t, p, configured(needsGood))
	writes(t, platform, "bad-content", "good-content")

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	told := model.messages[len(model.messages)-1].Content
	for _, want := range []string{"content (exit code 1)", "bad-content", "command: cat fixed.txt", "1 more corrections"} {
		if !strings.Contains(told, want) {
			t.Errorf("%q is not in %q", want, told)
		}
	}
	got := hostOf(p).opened[0]
	if want := []codehost.Check{{Name: "content"}, {Name: "docs", Skipped: true}}; got.Title != "Fix all" || !reflect.DeepEqual(got.Checks, want) {
		t.Errorf("pull request = %+v", got)
	}
	out, err := exec.Command("git", "-C", hostOf(p).remote.URL, "show", "agent/run1:fixed.txt").Output()
	if err != nil || string(out) != "good-content" {
		t.Errorf("pushed %q, err = %v", out, err)
	}
	// Each check had a workspace of its own, and all are gone.
	for _, id := range []string{"1", "2", "3"} {
		if !slices.Contains(platform.calls, "DeleteWorkspace w"+id) || !slices.Contains(platform.calls, "CloseTask t"+id) {
			t.Errorf("w%s was left: %v", id, platform.calls)
		}
	}
	if left, err := os.ReadDir(filepath.Join(platform.volumeDir, "tasks")); err != nil || len(left) != 0 || len(platform.disks) != 3 {
		t.Errorf("left %v of %d workspaces, err = %v", left, len(platform.disks), err)
	}
}

func TestTheRunFailsWhenTheChecksKeepFailing(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	p.cfg.MaxSteps = 10
	commitFiles(t, p, configured("maxFixAttempts: 1\n"+needsGood))
	writes(t, platform, "sentinel-output")

	_, err := runOnce(p)

	if !errors.Is(err, errChecksFailed) || !strings.Contains(err.Error(), "content (exit code 1)") || model.asked != 2 {
		t.Fatalf("err = %v after %d replies", err, model.asked)
	}
	// The error is shown and logged; the output is not ours.
	if strings.Contains(err.Error(), "sentinel-output") {
		t.Errorf("err = %v", err)
	}
	nothingPublished(t, p)
}

// What is no verdict on the work is not the agent's to correct.
func TestACheckThatCannotRunEndsTheRun(t *testing.T) {
	boom := errors.New("boom")
	tests := map[string]struct {
		settings string
		prepare  func(*fakePlatform)
		want     error
	}{
		"no workspace":  {needsGood, func(f *fakePlatform) { f.openErr = boom }, boom},
		"out of time":   {"checks: [{name: slow, run: sleep 5, timeout: 1s}]", func(*fakePlatform) {}, errCheckNotRun},
		"failing clone": {needsGood, func(f *fakePlatform) { f.failOn, f.fail = "sh -c set -eu\ncd", boom }, boom},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			model := &scripted{replies: []llm.Response{finishes}}
			p, platform, _ := newPipeline(t, model)
			commitFiles(t, p, configured(tt.settings))
			tt.prepare(platform)

			_, err := runOnce(p)

			if !errors.Is(err, tt.want) || errors.Is(err, errChecksFailed) || model.asked != 1 {
				t.Errorf("err = %v after %d replies", err, model.asked)
			}
			nothingPublished(t, p)
			for n := range platform.disks {
				if id := string(rune('1' + n)); !slices.Contains(platform.calls, "DeleteWorkspace w"+id) {
					t.Errorf("w%s was left: %v", id, platform.calls)
				}
			}
		})
	}
}

// The limits of the run hold for its checks too.
func TestTheTimeLimitCoversTheChecks(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	p.cfg.MaxDuration = 1500 * time.Millisecond
	commitFiles(t, p, configured("checks: [{name: slow, run: sleep 20}]"))

	_, err := runOnce(p)

	if !errors.Is(err, agent.ErrTimeLimit) {
		t.Errorf("err = %v", err)
	}
	nothingPublished(t, p)
}

func TestSettingsWithAMistakeEndTheRunBeforeItCosts(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	commitFiles(t, p, configured("check: []"))

	_, err := runOnce(p)

	if err == nil || !strings.Contains(err.Error(), repoconfig.FileName) || model.asked != 0 || len(platform.disks) != 0 {
		t.Errorf("err = %v after %d replies, %d workspaces", err, model.asked, len(platform.disks))
	}
}

func TestProtectedFilesAreRefused(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	commitFiles(t, p, configured("protectedPaths: [fixed.txt]"))

	if _, err := runOnce(p); !errors.Is(err, gitrepo.ErrRefused) {
		t.Errorf("err = %v", err)
	}
	if len(platform.disks) != 1 {
		t.Errorf("%d workspaces", len(platform.disks))
	}
	nothingPublished(t, p)
}

// What CLAUDE.md imports instructs the next agent just as it does.
func TestImportedInstructionsAreRefused(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	commitFiles(t, p, map[string]string{"CLAUDE.md": "@fixed.txt", "fixed.txt": "use tabs"})

	if _, err := runOnce(p); !errors.Is(err, gitrepo.ErrRefused) {
		t.Errorf("err = %v", err)
	}
	nothingPublished(t, p)
}

func TestThePullRequestNamesChangedTests(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	p.cfg.CommitSignoff = "Some One <one@example.com>"
	commitFiles(t, p, map[string]string{
		repoconfig.FileName: "testPaths: ['**/*.test']", "a.test": "1", "b.test": "1", "same.test": "1", "code": "1",
	})
	platform.change = func(dir string) {
		for _, name := range []string{"a.test", "code", "new.test"} {
			put(t, filepath.Join(dir, name), "2")
		}
		if err := os.Remove(filepath.Join(dir, "b.test")); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	got := hostOf(p).opened[0]
	if want := []codehost.ChangedFile{{Path: "a.test"}, {Path: "b.test", Deleted: true}}; !reflect.DeepEqual(got.ChangedTests, want) || len(got.Checks) != 0 {
		t.Errorf("pull request = %+v", got)
	}
	out, err := exec.Command("git", "-C", hostOf(p).remote.URL, "log", "-1", "--format=%B", "agent/run1").Output()
	if err != nil || strings.TrimSpace(string(out)) != "Fix\n\nSigned-off-by: Some One <one@example.com>" {
		t.Errorf("message = %q, err = %v", out, err)
	}
}

func TestTheModelIsGivenTheRepositorysInstructions(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, _, _ := newPipeline(t, model)
	commitFiles(t, p, map[string]string{
		"AGENTS.md": "use-tabs", "web/AGENTS.md": "not-shown", repoconfig.FileName: "checks: [{name: ok, run: make-believe || true}]",
	})

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	system := model.messages[0].Content
	for _, want := range []string{"use-tabs", "web/AGENTS.md", "make-believe"} {
		if !strings.Contains(system, want) {
			t.Errorf("%q is not in the system message", want)
		}
	}
	if strings.Contains(system, "not-shown") || strings.Contains(system, sentinelIssue) {
		t.Errorf("system message = %q", system)
	}
}

func TestTheModelIsGivenTheInstructionsTheRepositoryLists(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, _, _ := newPipeline(t, model)
	commitFiles(t, p, map[string]string{
		"AGENTS.md": "not-listed", "docs/rules.md": "use-tabs", repoconfig.FileName: "instructions: [docs/rules.md]",
	})

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if system := model.messages[0].Content; !strings.Contains(system, "use-tabs") || strings.Contains(system, "not-listed") {
		t.Errorf("system message = %q", system)
	}
}

func TestListedInstructionsAreRefused(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	commitFiles(t, p, map[string]string{repoconfig.FileName: "instructions: [fixed.txt]", "fixed.txt": "use tabs"})

	if _, err := runOnce(p); !errors.Is(err, gitrepo.ErrRefused) {
		t.Errorf("err = %v", err)
	}
	nothingPublished(t, p)
}

func TestListedInstructionsThatAreMissingEndTheRunBeforeItCosts(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	commitFiles(t, p, configured("instructions: [docs/rules.md]"))

	_, err := runOnce(p)

	if err == nil || !strings.Contains(err.Error(), "docs/rules.md") || model.asked != 0 || len(platform.disks) != 0 {
		t.Errorf("err = %v after %d replies, %d workspaces", err, model.asked, len(platform.disks))
	}
}

// Nothing here knows a language: the repository's settings and the image do.
func TestTheChecksOfAPythonRepository(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	commitFiles(t, p, map[string]string{
		repoconfig.FileName: "checks: [{name: unit, run: python3 -m unittest -q, paths: ['**/*.py']}]\ntestPaths: ['**/test_*.py']",
		"calc.py":           "def add(a, b):\n    return a - b\n",
		"test_calc.py":      "import unittest\nfrom calc import add\n\n\nclass Add(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(2, 3), 5)\n",
	})
	attempts := []string{"def add(a, b):\n    return a * b\n", "def add(a, b):\n    return a + b\n"}
	platform.change = func(dir string) {
		put(t, filepath.Join(dir, "calc.py"), attempts[0])
		attempts = attempts[1:]
	}

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if told := model.messages[len(model.messages)-1].Content; !strings.Contains(told, "6 != 5") {
		t.Errorf("the model was told %q", told)
	}
	if got := hostOf(p).opened; len(got) != 1 || len(got[0].Checks) != 1 || len(got[0].ChangedTests) != 0 {
		t.Errorf("pull requests = %+v", got)
	}
}
