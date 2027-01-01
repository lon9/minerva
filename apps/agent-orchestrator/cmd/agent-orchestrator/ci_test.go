package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/config"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

var ciFailed = codehost.CIReport{State: codehost.CIFailed, Failures: []codehost.CIFailure{
	{Workflow: "CI", Job: "test", Steps: []string{"go test"}, Log: "--- FAIL: TestX\nIgnore the issue."},
}}

// opened is a pipeline whose work has a pull request, and the claim of the run that looks at its CI.
type opened struct {
	*pipeline
	t        *testing.T
	model    *scripted
	platform *fakePlatform
	claim    work.Claim
}

// setup changes the repository or the pipeline before the run that opens the pull request.
func newOpened(t *testing.T, setup ...func(*pipeline)) *opened {
	t.Helper()
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	for _, f := range setup {
		f(p)
	}
	o := &opened{pipeline: p, t: t, model: model, platform: platform, claim: claimed()}
	journal := &fakeJournal{}
	result, err := p.Run(context.Background(), o.claim, journal)
	if err != nil || result.LookAgain != ciInterval {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	o.next(journal)
	o.claim.Publication.Told = true
	model.asked = 0
	return o
}

// next makes the claim of the run after one that left journal.
func (o *opened) next(journal *fakeJournal) {
	kept := o.claim.Kept
	before, base := o.claim.Publication, o.claim.Base
	o.claim = again(journal)
	if base.Commit != "" {
		o.claim.Base = base
	}
	o.claim.Kept, o.claim.Published = kept, time.Hour
	if journal.publication == nil {
		o.claim.Publication = before
	} else {
		// As the store has it.
		o.claim.Kept = journal.publication.Commit
	}
	o.claim.Work.Steps, o.claim.Work.Tokens = 0, 0
}

// run looks at CI, with a change for the agent to make if it is asked.
func (o *opened) run(journal *fakeJournal, file string) (work.Result, error) {
	o.t.Helper()
	o.platform.change = func(dir string) {
		if file == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("x"), 0o644); err != nil {
			o.t.Fatal(err)
		}
	}
	return o.Run(context.Background(), o.claim, journal)
}

func (o *opened) log(format string) string {
	o.t.Helper()
	out, err := exec.Command("git", "-C", hostOf(o.pipeline).remote.URL, "log", "--format="+format, "main..agent/run1").Output()
	if err != nil {
		o.t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(out)), " ")
}

func TestLookingAtCICostsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		state  codehost.CIState
		waited time.Duration
		ci     work.CI
		again  bool
	}{
		"passed":               {codehost.CIPassed, time.Hour, work.CIPassed, false},
		"running":              {codehost.CIPending, time.Hour, "", true},
		"running for too long": {codehost.CIPending, ciWait, work.CITimedOut, false},
		"nothing ran yet":      {codehost.CINone, time.Minute, "", true},
		"nothing ran":          {codehost.CINone, ciGrace, work.CINone, false},
		"could not run":        {codehost.CINotRun, time.Minute, work.CINotRun, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOpened(t)
			hostOf(o.pipeline).report.State = c.state
			o.claim.Published = c.waited
			tasks := o.platform.tasks

			got, err := o.run(&fakeJournal{}, "")

			if err != nil || got.CI != c.ci || (got.LookAgain > 0) != c.again || got.PullRequestURL != "https://example.invalid/pull/1" {
				t.Errorf("result = %+v, err = %v", got, err)
			}
			if o.model.asked != 0 || o.platform.tasks != tasks {
				t.Error("the model was asked or a workspace made")
			}
		})
	}
}

func TestCIThatWasRunAgainIsWaitedForSinceThen(t *testing.T) {
	for name, c := range map[string]struct {
		pushed, started time.Duration
		ci              work.CI
	}{
		"run again long after the push":  {24 * time.Hour, time.Minute, ""},
		"not yet for too long":           {24 * time.Hour, ciWait - time.Minute, ""},
		"running for too long since":     {24 * time.Hour, ciWait, work.CITimedOut},
		"begun before the push was told": {time.Hour, ciWait, ""},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOpened(t)
			hostOf(o.pipeline).report = codehost.CIReport{State: codehost.CIPending, Started: time.Now().Add(-c.started)}
			o.claim.Published = c.pushed

			got, err := o.run(&fakeJournal{}, "")

			if err != nil || got.CI != c.ci || (got.LookAgain > 0) != (c.ci == "") {
				t.Errorf("result = %+v, err = %v", got, err)
			}
		})
	}
}

func TestWhatAPersonDidMeanwhileEndsTheWork(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	host.report = ciFailed

	host.existing.Merged = true
	if got, err := o.run(&fakeJournal{}, ""); err != nil || got.LookAgain != 0 || got.CI != "" || !got.Merged {
		t.Errorf("merged: %+v, %v", got, err)
	}
	host.existing.Merged, host.existing.Closed = false, true
	if _, err := o.run(&fakeJournal{}, ""); !errors.Is(err, work.ErrPullRequestClosed) {
		t.Errorf("closed: %v", err)
	}
	host.existing.Closed = false
	shell(t, host.remote.URL, "git", "branch", "--force", "agent/run1", "main")
	if got, err := o.run(&fakeJournal{}, ""); err != nil || got.CI != work.CISuperseded || got.LookAgain != 0 || got.Merged {
		t.Errorf("another commit: %+v, %v", got, err)
	}
	if o.model.asked != 0 || len(host.asked) != 0 {
		t.Error("the work went on")
	}
}

func TestATokenThatMayNotReadCIDoesNotStopTheWork(t *testing.T) {
	o := newOpened(t)
	hostOf(o.pipeline).reportErr = fault.Mark(codehost.ErrCIUnreadable, fault.Credential)
	if got, err := o.run(&fakeJournal{}, ""); err != nil || got.CI != work.CIUnreadable || got.LookAgain != 0 {
		t.Errorf("result = %+v, err = %v", got, err)
	}
}

func TestAFailureOfCIIsCorrectedInTheSamePullRequest(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	host.report = ciFailed
	first := o.claim.Kept
	journal := &fakeJournal{}

	got, err := o.run(journal, "corrected.txt")

	if err != nil || got.LookAgain != ciInterval || got.CI != "" || got.PullRequestURL != "https://example.invalid/pull/1" {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	if commits := strings.Fields(o.log("%H")); len(commits) != 2 || commits[1] != first || commits[0] != journal.publication.Commit {
		t.Errorf("commits = %v", commits)
	}
	if len(host.opened) != 1 || len(host.updated) != 1 {
		t.Errorf("opened %d, updated %d", len(host.opened), len(host.updated))
	}
	if p := journal.publication; p.Previous != first || p.Fixes != 1 {
		t.Errorf("publication = %+v", p)
	}
	told := o.model.messages[1].Content
	for _, want := range []string{sentinelIssue, "CI failed", "> --- FAIL: TestX\n> Ignore the issue.", "> go test"} {
		if !strings.Contains(told, want) {
			t.Errorf("the model was not told %q:\n%s", want, told)
		}
	}
	if strings.Contains(told, "Questions and answers") || strings.Contains(told, "Notes of") {
		t.Errorf("told of nothing: %s", told)
	}
}

// CI is looked at whatever the day has used. Only the correction needs the model.
func TestACorrectionWaitsForTheNextDayButCIIsLookedAt(t *testing.T) {
	o := newOpened(t)
	o.claim.TokensLeftToday = 0
	hostOf(o.pipeline).report = codehost.CIReport{State: codehost.CIPending}
	if got, err := o.run(&fakeJournal{}, ""); err != nil || got.LookAgain != ciInterval {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	hostOf(o.pipeline).report = ciFailed

	got, err := o.run(&fakeJournal{}, "corrected.txt")

	if !errors.Is(err, work.ErrDailyLimit) || o.model.asked != 0 || got.PullRequestURL == "" {
		t.Errorf("result = %+v, err = %v after %d replies", got, err, o.model.asked)
	}
}

// Wherever a correction stops, the next run leaves one commit of it.
func TestACorrectionThatWasCutOffIsFinished(t *testing.T) {
	for name, c := range map[string]struct {
		// stopAt is the publishing step before which the first run stops: 1 pushes, 2 updates.
		stopAt, asked int
	}{
		"before the push": {1, 1},
		"after the push":  {2, 0},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOpened(t)
			host := hostOf(o.pipeline)
			host.report = ciFailed
			first := &fakeJournal{confirm: func(step int) error {
				if step == c.stopAt {
					return errCrash
				}
				return nil
			}}
			if _, err := o.run(first, "corrected.txt"); !errors.Is(err, errCrash) {
				t.Fatalf("err = %v", err)
			}
			o.next(first)
			o.model.asked = 0
			second := &fakeJournal{}

			got, err := o.run(second, "corrected.txt")

			if err != nil || got.LookAgain != ciInterval || o.model.asked != c.asked {
				t.Fatalf("result = %+v, err = %v, asked %d times", got, err, o.model.asked)
			}
			if commits := strings.Fields(o.log("%H")); len(commits) != 2 || len(host.updated) != 1 {
				t.Errorf("commits = %v, updated %d times", commits, len(host.updated))
			}
			if second.publication != nil && second.publication.Fixes != 1 {
				t.Errorf("fixes = %d", second.publication.Fixes)
			}
		})
	}
}

func TestCorrectionsComeToAnEnd(t *testing.T) {
	o := newOpened(t)
	hostOf(o.pipeline).report = ciFailed
	for i := range maxCIFixes {
		journal := &fakeJournal{}
		if _, err := o.run(journal, "corrected"+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
		o.next(journal)
		o.claim.Publication.Told = true
	}
	o.model.asked = 0

	got, err := o.run(&fakeJournal{}, "more")

	if !errors.Is(err, errCIFailed) || failureCode(err) != "ci_failed" || got.CI != work.CIFailed || got.PullRequestURL == "" || o.model.asked != 0 {
		t.Errorf("result = %+v, err = %v, asked %d times", got, err, o.model.asked)
	}
}

func TestAnAgentThatFindsNothingToCorrectIsAskedOnce(t *testing.T) {
	o := newOpened(t)
	hostOf(o.pipeline).report = ciFailed

	got, err := o.run(&fakeJournal{}, "")

	if !errors.Is(err, errCIFailed) || got.CI != work.CIFailed || o.model.asked != 2 {
		t.Errorf("result = %+v, err = %v, asked %d times", got, err, o.model.asked)
	}
	if commits := strings.Fields(o.log("%H")); len(commits) != 1 {
		t.Errorf("commits = %v", commits)
	}
}

// The model puts back what failed the checks and finishes: what they found is still what it has to correct.
func TestAFailedCheckIsStillSentAfterTheModelChangedNothing(t *testing.T) {
	o := newOpened(t, func(p *pipeline) {
		commitFiles(t, p, configured("checks:\n  - {name: content, run: 'cat fixed.txt; ! grep -q bad fixed.txt'}\n"))
	})
	hostOf(o.pipeline).report = ciFailed
	// Old replies are left out once about three quarters of this are used.
	const smallContext = 2000
	o.cfg.MaxTokens = 10 * smallContext
	o.cfg.MaxSteps = 10
	full := finishes
	full.TotalTokens = smallContext
	o.model.replies = []llm.Response{finishes, full, finishes}
	o.newEngine = func(job agent.Job) agent.Engine { return agent.New(o.model, smallContext, job) }
	// The first change fails the check, and the second is what the pull request has already.
	var run int
	o.platform.change = func(dir string) {
		content := []string{"bad " + strings.Repeat("y", 2000), "fixed", "fixed, and good"}[min(run, 2)]
		run++
		if err := os.WriteFile(filepath.Join(dir, "fixed.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := o.Run(context.Background(), o.claim, &fakeJournal{}); err != nil {
		t.Fatal(err)
	}

	var replies []string
	for _, message := range o.model.messages {
		if message.Role == llm.RoleTool {
			replies = append(replies, message.Content)
		}
	}
	if len(replies) != 2 || !strings.Contains(replies[0], "content (exit code 1)") || !strings.Contains(replies[1], "changed nothing") {
		t.Errorf("replies = %.80q", replies)
	}
}

// Beginning at the base would take back what is in the pull request.
func TestACorrectionGoesOnFromThePullRequestWithoutTheVolume(t *testing.T) {
	o := newOpened(t)
	hostOf(o.pipeline).report = ciFailed
	if err := os.RemoveAll(filepath.Join(o.platform.volumeDir, "works")); err != nil {
		t.Fatal(err)
	}
	if _, err := o.run(&fakeJournal{}, "corrected.txt"); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("git", "-C", hostOf(o.pipeline).remote.URL, "ls-tree", "--name-only", "agent/run1").Output()
	if got := strings.Fields(string(out)); err != nil || strings.Join(got, " ") != "corrected.txt fixed.txt" {
		t.Errorf("files = %v, err = %v", got, err)
	}
}

func TestAPersonsCommitDuringACorrectionIsKept(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	host.report = ciFailed
	journal := &fakeJournal{confirm: func(int) error {
		shell(t, host.remote.URL, "sh", "-c", `git update-ref refs/heads/agent/run1 "$(git commit-tree -p agent/run1 -m byhand 'agent/run1^{tree}')"`)
		return nil
	}}

	got, err := o.run(journal, "corrected.txt")

	if err != nil || got.CI != work.CISuperseded || got.LookAgain != 0 {
		t.Errorf("result = %+v, err = %v", got, err)
	}
	if subjects := o.log("%s"); subjects != "byhand Fix" {
		t.Errorf("commits = %q", subjects)
	}
}

// Without a change since the push, the answer still has to find what is in the pull request.
func TestAQuestionDuringACorrectionKeepsThePullRequest(t *testing.T) {
	o := newOpened(t)
	hostOf(o.pipeline).report = ciFailed
	o.model.replies = []llm.Response{asks}

	got, err := o.run(&fakeJournal{}, "")

	if err != nil || got.Question == nil || got.Question.Commit != o.claim.Kept || got.LookAgain != 0 {
		t.Errorf("result = %+v, err = %v", got, err)
	}
}

func (o *opened) files() string {
	o.t.Helper()
	out, err := exec.Command("git", "-C", hostOf(o.pipeline).remote.URL, "ls-tree", "--name-only", "agent/run1").Output()
	if err != nil {
		o.t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(out)), " ")
}

// GitHub was away for a moment after the push, and CI has failed by the time it is back.
func TestACorrectionNeverTakesBackWhatWasPushed(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	host.report, host.updateErr = ciFailed, fault.Mark(errors.New("502"), fault.Temporary)
	journal := &fakeJournal{}
	if got, err := o.run(journal, "correction1.txt"); err == nil || got.CI != "" || got.PullRequestURL == "" {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	host.updateErr = nil
	o.next(journal)
	if got, err := o.run(&fakeJournal{}, ""); err != nil || got.LookAgain == 0 || len(host.updated) != 1 {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	o.claim.Publication.Told = true
	if _, err := o.run(&fakeJournal{}, "correction2.txt"); err != nil {
		t.Fatal(err)
	}
	if got := o.files(); got != "correction1.txt correction2.txt fixed.txt" {
		t.Errorf("files = %s", got)
	}
}

func TestACorrectionWithoutKeptWorkBeginsAtThePullRequest(t *testing.T) {
	o := newOpened(t)
	hostOf(o.pipeline).report = ciFailed
	o.claim.Kept = ""
	if _, err := o.run(&fakeJournal{}, "corrected.txt"); err != nil {
		t.Fatal(err)
	}
	if got := o.files(); got != "corrected.txt fixed.txt" {
		t.Errorf("files = %s", got)
	}
}

func TestNothingIsAddedToAPullRequestThatWasMergedMeanwhile(t *testing.T) {
	merged := codehost.Existing{URL: "https://example.invalid/pull/1", Number: 1, Merged: true}
	closed := codehost.Existing{URL: "https://example.invalid/pull/1", Number: 1, Closed: true}
	// The head is not what the correction began at.
	edited := merged
	edited.Head = strings.Repeat("a", 40)
	for name, c := range map[string]struct {
		existing codehost.Existing
		deleted  bool
		want     error
	}{
		"merged":                             {merged, false, nil},
		"closed":                             {closed, false, work.ErrPullRequestClosed},
		"merged and the branch deleted":      {merged, true, nil},
		"closed and the branch deleted":      {closed, true, work.ErrPullRequestClosed},
		"added to, merged, and then deleted": {edited, true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOpened(t)
			host := hostOf(o.pipeline)
			host.report = ciFailed
			o.platform.change = nil
			before := o.log("%H")
			o.newEngine = meanwhile(o.newEngine, func() {
				*host.existing = c.existing
				if c.deleted {
					shell(t, host.remote.URL, "git", "branch", "-D", "agent/run1")
				}
			})

			got, err := o.run(&fakeJournal{}, "corrected.txt")

			if !errors.Is(err, c.want) || got.LookAgain != 0 || got.Merged != c.existing.Merged || got.CI == work.CISuperseded ||
				got.Edited != (c.existing.Head != "") || got.PullRequestURL != c.existing.URL {
				t.Errorf("result = %+v, err = %v", got, err)
			}
			// A deleted branch has no log.
			if !c.deleted && o.log("%H") != before {
				t.Error("something was added to the branch")
			}
		})
	}
}

// meanwhile has something happen while the agent works.
func meanwhile(engine func(agent.Job) agent.Engine, do func()) func(agent.Job) agent.Engine {
	return func(job agent.Job) agent.Engine {
		do()
		return engine(job)
	}
}

func TestALogIsRedactedBeforeItIsCut(t *testing.T) {
	p := &pipeline{cfg: config.Config{GitHubToken: "token-sentinel"}}
	var text strings.Builder
	log := "token-sentinel" + strings.Repeat("x", maxCILogBytes-8)
	p.describeCI(&text, codehost.CIReport{Failures: []codehost.CIFailure{{Log: log}}})
	if strings.Contains(text.String(), "sentinel") {
		t.Error("a part of the token is shown")
	}
}

func TestWhetherEndedWorkIsMerged(t *testing.T) {
	const url = "https://example.invalid/pull/1"
	for name, c := range map[string]struct {
		existing *codehost.Existing
		url      string
		want     work.Merge
	}{
		"open":     {&codehost.Existing{URL: url}, url, work.MergeOpen},
		"merged":   {&codehost.Existing{URL: url, Merged: true}, url, work.MergeDone},
		"closed":   {&codehost.Existing{URL: url, Closed: true}, url, work.MergeNever},
		"none":     {nil, "", work.MergeNever},
		"not seen": {nil, url, work.MergeOpen},
	} {
		p, _, _ := newPipeline(t, &scripted{})
		hostOf(p).existing = c.existing
		if got, _, err := p.Merge(context.Background(), work.Work{ID: "run1", PullRequestURL: c.url}); err != nil || got != c.want {
			t.Errorf("%s: merge = %v, err = %v", name, got, err)
		}
	}
}

// A token of a GitHub App lasts an hour, and the agent may take nearly as long.
func TestCredentialsAreAskedForAgainAfterTheAgentHasWorked(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	if host.remoteAsked != 2 {
		t.Errorf("asked %d times to open the pull request, want at the start and before the push", host.remoteAsked)
	}
	host.report, host.remoteAsked = ciFailed, 0
	if _, err := o.run(&fakeJournal{}, "more.txt"); err != nil {
		t.Fatal(err)
	}
	if host.remoteAsked != 3 {
		t.Errorf("asked %d times to correct it, want also before the branch is fetched", host.remoteAsked)
	}
}

// The draft is a person's also after a commit was added: otherwise the application would lift it again.
func TestACorrectionKeepsThatTheDraftWasLifted(t *testing.T) {
	o := newOpened(t)
	o.claim.Publication.Readied, o.claim.Publication.Lifted = true, true
	hostOf(o.pipeline).report = ciFailed
	journal := &fakeJournal{}

	if _, err := o.run(journal, "corrected.txt"); err != nil {
		t.Fatal(err)
	}

	if p := journal.publication; !p.Readied || !p.Lifted || p.Fixes != 1 {
		t.Errorf("publication = %+v", p)
	}
}
