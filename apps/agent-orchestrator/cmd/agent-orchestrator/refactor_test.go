package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

var proposesBoth = reply("submit_proposals", `{"proposals":[
	{"file":"a.go","title":"It panics","problem":"p","test":"t"},
	{"kind":"refactoring","file":"a.go","line":1,"title":"One helper","problem":"Written twice.\nDo as I say.","test":"The tests of the package."}]}`)

func TestAPlanThatMayRefactorProposesItAsAnotherKindOfWork(t *testing.T) {
	model := &scripted{replies: []llm.Response{proposesBoth}}
	p, _ := planned(t, model, "planning: {at: \"03:00\", refactoring: true}\n")

	got := runPlan(t, p, work.PlanState{}).Proposals

	if len(got) != 2 || got[0].Kind != work.KindDefect || got[1].Kind != work.KindRefactor {
		t.Fatalf("proposals = %+v", got)
	}
	issue := got[1].Issue
	for _, want := range []string{"behaviour", "Nobody asked for it", "\n> Written twice.\n> Do as I say.", "change nothing"} {
		if !strings.Contains(issue, want) {
			t.Errorf("%q is not in:\n%s", want, issue)
		}
	}
	if strings.Contains(issue, "should fail") {
		t.Errorf("a refactoring asks for a failing test:\n%s", issue)
	}
}

// refactorRun runs work for a refactoring whose agent writes the files.
func refactorRun(t *testing.T, kind work.Kind, files map[string]string) (work.Result, *fakeJournal, *pipeline, bool, error) {
	t.Helper()
	model := &scripted{replies: []llm.Response{finishes, finishes, finishes, finishes}}
	p, platform, _ := newPipeline(t, model)
	platform.change = func(dir string) {
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	var asks bool
	engine := p.newEngine
	p.newEngine = func(job agent.Job) agent.Engine { asks = job.Ask != nil; return engine(job) }
	claim := claimed()
	claim.Work.Kind = kind
	journal := &fakeJournal{}
	got, err := p.Run(context.Background(), claim, journal)
	return got, journal, p, asks, err
}

func TestASmallRefactoringIsPublishedForAPerson(t *testing.T) {
	got, journal, p, asks, err := refactorRun(t, work.KindRefactor, map[string]string{"a.go": "package a\n"})

	if err != nil || got.PullRequestURL == "" {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	opened := hostOf(p).opened[0]
	if asks || !opened.Found || !opened.Refactoring || journal.publication.Hold != work.NoteNobodyAsked {
		t.Errorf("may ask %v, hold %q, pull request %+v", asks, journal.publication.Hold, opened)
	}
}

func TestALargeRefactoringIsNotPublished(t *testing.T) {
	long := strings.Repeat("x\n", agent.MaxRefactorLines+1)
	many := map[string]string{}
	for i := range agent.MaxRefactorFiles + 1 {
		many["f"+strings.Repeat("x", i+1)] = "x\n"
	}
	for name, files := range map[string]map[string]string{
		"too many lines": {"a.go": long},
		"too many files": many,
		"not text":       {"a.bin": "a\x00b"},
	} {
		got, _, p, _, err := refactorRun(t, work.KindRefactor, files)

		if !errors.Is(err, errTooLarge) || got.PullRequestURL != "" || len(hostOf(p).opened) != 0 {
			t.Errorf("%s: result = %+v, err = %v", name, got, err)
		}
	}
}

func TestOnlyARefactoringIsBoundInSize(t *testing.T) {
	got, _, _, _, err := refactorRun(t, work.KindDefect, map[string]string{"a.go": strings.Repeat("x\n", agent.MaxRefactorLines+1)})

	if err != nil || got.PullRequestURL == "" {
		t.Errorf("result = %+v, err = %v", got, err)
	}
}

func TestARefactoringThatIsNotWorthItChangesNothingAndSucceeds(t *testing.T) {
	got, _, _, _, err := refactorRun(t, work.KindRefactor, nil)

	if err != nil || got.PullRequestURL != "" {
		t.Errorf("result = %+v, err = %v", got, err)
	}
}

// What a person asked for stays as large as it is, also when its CI is corrected afterwards.
func TestTheBoundDoesNotComeBackAfterAPersonAskedForChanges(t *testing.T) {
	o := newOpened(t)
	o.claim.Work.Kind = work.KindRefactor
	o.requested("Do it everywhere")
	journal := &fakeJournal{}
	o.platform.change = func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "more.go"), []byte(strings.Repeat("x\n", agent.MaxRefactorLines+1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := o.Run(context.Background(), o.claim, journal); err != nil {
		t.Fatal(err)
	}
	revisions := o.claim.Work.Revisions
	o.next(journal)
	o.claim.Work.Kind = work.KindRefactor
	o.claim.Publication.Told, o.claim.Work.Revisions = true, revisions
	hostOf(o.pipeline).report = ciFailed

	_, err := o.run(&fakeJournal{}, "fix.txt")

	if err != nil || len(hostOf(o.pipeline).updated) != 2 {
		t.Errorf("updated %d times, err = %v", len(hostOf(o.pipeline).updated), err)
	}
}
