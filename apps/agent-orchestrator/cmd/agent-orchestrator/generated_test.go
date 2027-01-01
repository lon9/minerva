package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// makesUpper makes gen/out.txt from src.txt.
const makesUpper = "generated: {paths: ['gen/**'], run: 'mkdir -p gen && tr a-z A-Z < src.txt > gen/out.txt'}\n"

func generating(t *testing.T, settings string, changed map[string]string) (*pipeline, *fakePlatform) {
	t.Helper()
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	commitFiles(t, p, map[string]string{".agent-orchestrator.yaml": settings, "src.txt": "old\n", "gen/out.txt": "OLD\n"})
	platform.change = func(dir string) {
		for name, content := range changed {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(dir, name), content)
		}
	}
	return p, platform
}

func TestOnlyWhatTheGeneratorMakesAgainCountsAsGenerated(t *testing.T) {
	right := map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW\n"}
	for name, c := range map[string]struct {
		settings string
		changed  map[string]string
		want     []string
	}{
		"made again":                      {makesUpper, right, []string{"gen/out.txt"}},
		"changed by hand":                 {makesUpper, map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW, and more\n"}, nil},
		"a file by hand beside":           {makesUpper, map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW\n", "gen/mine.txt": "by hand\n"}, []string{"gen/out.txt"}},
		"a generator that does nothing":   {"generated: {paths: ['gen/**'], run: 'true'}", right, nil},
		"a generator that fails":          {"generated: {paths: ['gen/**'], run: 'exit 1'}", right, nil},
		"a generator that takes too long": {"generated: {paths: ['gen/**'], run: 'sleep 5', timeout: 1s}", right, nil},
		"no setting":                      {"review: true", right, nil},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := generating(t, c.settings, c.changed)

			if _, err := runOnce(p); err != nil {
				t.Fatal(err)
			}

			if got := hostOf(p).opened[0].Generated; !slices.Equal(got, c.want) {
				t.Errorf("generated = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTheGeneratorRunsInAWorkspaceOfItsOwnAndOnlyWhenNeeded(t *testing.T) {
	for name, c := range map[string]struct {
		settings string
		changed  map[string]string
		want     int
	}{
		"a generated file changed": {makesUpper, map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW\n"}, 2},
		"none changed":             {makesUpper, map[string]string{"src.txt": "new\n"}, 1},
		"no setting":               {"review: true", map[string]string{"gen/out.txt": "NEW\n"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			p, platform := generating(t, c.settings, c.changed)

			if _, err := runOnce(p); err != nil {
				t.Fatal(err)
			}

			if len(platform.disks) != c.want {
				t.Errorf("workspaces = %d, want %d", len(platform.disks), c.want)
			}
			if left, err := os.ReadDir(filepath.Join(platform.volumeDir, "tasks")); err != nil || len(left) != 0 {
				t.Errorf("left %v, err = %v", left, err)
			}
		})
	}
}

type reads struct{ task *string }

func (r reads) Run(_ context.Context, task string) (agent.Outcome, error) {
	*r.task = task
	return agent.Outcome{Review: &agent.Report{}}, nil
}

func TestTheReviewerIsNotShownWhatWasMadeAgain(t *testing.T) {
	p, _ := generating(t, makesUpper, map[string]string{"src.txt": "sentinel\n", "gen/out.txt": "SENTINEL\n"})
	var task string
	p.newReviewer = func(agent.Job) agent.Engine { return reads{&task} }

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(task, "+sentinel") || strings.Contains(task, "SENTINEL") || !strings.Contains(task, "gen/out.txt") {
		t.Errorf("task = %q", task)
	}
}

func TestGeneratedFilesDoNotCountTowardWhatIsMergedByItself(t *testing.T) {
	big := codehost.PullFile{Path: "gen/out.txt", Lines: maxMergeLines + 1, NoText: true}
	for name, c := range map[string]struct {
		generated []string
		files     []codehost.PullFile
		want      work.MergeNote
	}{
		"made again":          {[]string{"gen/out.txt"}, []codehost.PullFile{big, {Path: "src.txt", Lines: 1}}, ""},
		"not made again":      {nil, []codehost.PullFile{big, {Path: "src.txt", Lines: 1}}, work.NoteTooLarge},
		"renamed":             {[]string{"gen/out.txt"}, []codehost.PullFile{{Path: "gen/out.txt", Previous: "src.txt", Lines: maxMergeLines + 1}, {Path: "a"}}, work.NoteTooLarge},
		"not all files known": {[]string{"gen/out.txt"}, []codehost.PullFile{big}, work.NoteTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			o := mergeable(t)
			o.claim.Publication.Generated = c.generated
			h := hostOf(o.pipeline)
			h.file = []byte("merge: auto\n" + makesUpper)
			h.pull.Files, h.pull.Lines, h.pull.Unreadable, h.pull.Listed = 2, maxMergeLines+2, true, c.files

			result, err := o.run(&fakeJournal{}, "")

			if err != nil || result.MergeNote != c.want {
				t.Errorf("note = %q, err = %v", result.MergeNote, err)
			}
		})
	}
}

// failingRead answers for a generated file as the platform does for one over its limit.
type failingRead struct {
	agent.Workspace
	err error
}

func (f failingRead) ReadFile(context.Context, string) ([]byte, error) { return nil, f.err }

func TestAFileTooLargeToReadIsNotMadeAgain(t *testing.T) {
	p, _ := generating(t, makesUpper, map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW\n"})
	open := p.workspaces
	p.workspaces = func(id string) agent.Workspace {
		return failingRead{open(id), status.Error(codes.ResourceExhausted, "the file is too large")}
	}

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if got := hostOf(p).opened[0].Generated; got != nil {
		t.Errorf("generated = %q", got)
	}
}

func TestASlowGeneratorLeavesTimeToPublish(t *testing.T) {
	p, _ := generating(t, "generated: {paths: ['gen/**'], run: 'sleep 30'}", map[string]string{"gen/out.txt": "NEW\n"})
	p.cfg.MaxDuration = 8 * time.Second

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if len(hostOf(p).opened) != 1 {
		t.Errorf("pull requests = %d", len(hostOf(p).opened))
	}
}

func TestNarrowedSettingsHoldForAPullRequestThatWaits(t *testing.T) {
	o := mergeable(t)
	o.claim.Publication.Generated = []string{"gen/out.txt"}
	h := hostOf(o.pipeline)
	h.pull.Files, h.pull.Lines = 1, maxMergeLines+1
	h.pull.Listed = []codehost.PullFile{{Path: "gen/out.txt", Lines: maxMergeLines + 1}}

	// The settings of the default branch name no generator.
	result, err := o.run(&fakeJournal{}, "")

	if err != nil || result.MergeNote != work.NoteTooLarge {
		t.Errorf("note = %q, err = %v", result.MergeNote, err)
	}
}

// The generator is what the repository asks for on top: a workspace for it that cannot be had, as with a
// quota, must not have the whole work done again.
func TestAGeneratorThatCannotBeRunDoesNotStopTheWork(t *testing.T) {
	right := map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW\n"}
	full := status.Error(codes.ResourceExhausted, "quota")
	for name, prepare := range map[string]func(*pipeline, *fakePlatform){
		"no workspace": func(_ *pipeline, f *fakePlatform) { f.openErr = full },
		"the checkout fails": func(_ *pipeline, f *fakePlatform) {
			f.failOn, f.fail = "sh -c set -eu\ncd", full
		},
		"the command cannot be started": func(p *pipeline, _ *fakePlatform) {
			open := p.workspaces
			p.workspaces = func(id string) agent.Workspace { return failingStart{open(id), full} }
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, platform := generating(t, makesUpper, right)
			prepare(p, platform)

			if _, err := runOnce(p); err != nil {
				t.Fatal(err)
			}

			if got := hostOf(p).opened[0].Generated; got != nil {
				t.Errorf("generated = %q", got)
			}
		})
	}
}

type failingStart struct {
	agent.Workspace
	err error
}

func (f failingStart) Start(context.Context, []string, time.Duration) (string, error) {
	return "", f.err
}

func TestALargeFileMadeAgainLeavesTheReviewWholeAndNothingHeld(t *testing.T) {
	large := "new\n" + strings.Repeat("line of generated text\n", 3000)
	settings := "checks: [{name: ok, run: 'true'}]\n" +
		"generated: {paths: ['gen/**'], run: \"mkdir -p gen && (cat src.txt; yes 'line of generated text' | head -3000) > gen/out.txt\"}\n"
	p, _ := generating(t, settings, map[string]string{"src.txt": "new\n", "gen/out.txt": large})
	p.newReviewer = func(agent.Job) agent.Engine { return approves{} }
	journal := &fakeJournal{}

	if _, err := p.Run(context.Background(), claimed(), journal); err != nil {
		t.Fatal(err)
	}

	opened := hostOf(p).opened[0]
	if !slices.Equal(opened.Generated, []string{"gen/out.txt"}) || opened.Review == nil || opened.Review.Partial {
		t.Errorf("generated = %q, review = %+v", opened.Generated, opened.Review)
	}
	if journal.publication.Hold != "" {
		t.Errorf("hold = %q", journal.publication.Hold)
	}
}

// findsOnce reports a problem the first time, and counts how often it was asked.
type findsOnce struct{ asked *int }

func (f findsOnce) Run(context.Context, string) (agent.Outcome, error) {
	*f.asked++
	report := &agent.Report{}
	if *f.asked == 1 {
		report.Findings = []agent.Finding{{Severity: "major", File: "src.txt", Problem: "wrong"}}
	}
	return agent.Outcome{Review: report}, nil
}

func TestAnotherListOfGeneratedFilesIsReviewedAgain(t *testing.T) {
	// The generator works the first time only: the second finish has the same content and nothing left out.
	marker := filepath.Join(t.TempDir(), "ran")
	settings := "generated: {paths: ['gen/**'], run: 'test ! -e " + marker + " && touch " + marker + " && mkdir -p gen && tr a-z A-Z < src.txt > gen/out.txt'}\n"
	p, _ := generating(t, settings, map[string]string{"src.txt": "new\n", "gen/out.txt": "NEW\n"})
	p.cfg.MaxSteps = 20
	asked := 0
	p.newReviewer = func(agent.Job) agent.Engine { return findsOnce{&asked} }

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	if got := hostOf(p).opened[0].Generated; asked != 2 || got != nil {
		t.Errorf("reviews = %d, generated = %q", asked, got)
	}
}
