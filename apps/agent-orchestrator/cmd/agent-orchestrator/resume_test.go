package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/config"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

var errCrash = errors.New("crash")

// again is the claim of a run after one that left journal.
func again(journal *fakeJournal) work.Claim {
	claim := claimed()
	claim.RunID, claim.Work.Attempts, claim.Base, claim.Publication = "r2", 2, journal.base, journal.publication
	claim.Work.Steps, claim.Work.Tokens = journal.steps, journal.tokens
	return claim
}

// Wherever a run stops, the next one leaves one branch and one pull request.
func TestARunThatWasCutOffIsFinished(t *testing.T) {
	for name, c := range map[string]struct {
		// stopAt is the publishing step before which the first run stops: 1 pushes, 2 opens.
		stopAt int
		asked  int
	}{
		"before the push":        {stopAt: 1, asked: 2},
		"after the push":         {stopAt: 2, asked: 1},
		"after the pull request": {stopAt: 0, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			model := &scripted{replies: []llm.Response{finishes}}
			p, _, _ := newPipeline(t, model)
			first := &fakeJournal{confirm: func(step int) error {
				if step == c.stopAt {
					return errCrash
				}
				return nil
			}}
			if _, err := p.Run(context.Background(), claimed(), first); c.stopAt != 0 && !errors.Is(err, errCrash) {
				t.Fatalf("err = %v", err)
			}

			got, err := p.Run(context.Background(), again(first), &fakeJournal{})

			if err != nil || got.PullRequestURL != "https://example.invalid/pull/1" {
				t.Fatalf("result = %+v, err = %v", got, err)
			}
			if got := branches(t, p); got != "agent/run1 main" {
				t.Errorf("branches = %q", got)
			}
			if got := hostOf(p).opened; len(got) != 1 || got[0].Title != "Fix" || got[0].Summary != "Done" {
				t.Errorf("pull requests = %+v", got)
			}
			if model.asked != c.asked {
				t.Errorf("the model was asked %d times, want %d", model.asked, c.asked)
			}
		})
	}
}

func TestAPullRequestWhoseAnswerWasLostIsFound(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	hostOf(p).err, hostOf(p).answerLost = errors.New("connection reset"), true

	if url, err := runOnce(p); err != nil || url != "https://example.invalid/pull/1" {
		t.Errorf("url = %q, err = %v", url, err)
	}
}

func TestAClosedPullRequestIsNotOpenedAgain(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	hostOf(p).existing = &codehost.Existing{URL: "https://example.invalid/pull/9", Closed: true}

	url, err := runOnce(p)

	if !errors.Is(err, work.ErrPullRequestClosed) || url != "https://example.invalid/pull/9" {
		t.Errorf("url = %q, err = %v", url, err)
	}
	if model.asked != 0 || len(hostOf(p).opened) != 0 || platform.tasks != 0 {
		t.Error("the work went on")
	}
}

// Somebody added a commit, or the database is older than the branch.
func TestABranchWithAnotherCommitStopsTheWork(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	shell(t, hostOf(p).remote.URL, "git", "branch", "agent/run1")

	if _, err := runOnce(p); !errors.Is(err, errBranchTaken) || failureCode(err) != "branch_taken" {
		t.Errorf("err = %v", err)
	}
	if len(hostOf(p).opened) != 0 {
		t.Error("a pull request was opened")
	}
}

// What was merged since the first run must not end up in the work's difference, and new settings and
// instructions do not apply to it.
func TestTheBaseStaysWhenTheBranchMovesOn(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, _, _ := newPipeline(t, model)
	commitFiles(t, p, map[string]string{".agent-orchestrator.yaml": "instructions: [rules.md]", "rules.md": "use-tabs"})
	origin := hostOf(p).remote.URL
	first := &fakeJournal{confirm: func(int) error { return errCrash }}
	if _, err := p.Run(context.Background(), claimed(), first); !errors.Is(err, errCrash) {
		t.Fatalf("err = %v", err)
	}
	for name, content := range map[string]string{"other.txt": "by someone else", "rules.md": "use-spaces", ".agent-orchestrator.yaml": "not: valid"} {
		if err := os.WriteFile(filepath.Join(origin, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shell(t, origin, "git", "add", "-A")
	shell(t, origin, "git", "commit", "--quiet", "-m", "moved on")

	second := &fakeJournal{}
	if _, err := p.Run(context.Background(), again(first), second); err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command("git", "-C", origin, "log", "--format=%P", "--name-only", "-1", "agent/run1").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(out)); len(got) != 2 || got[0] != first.base.Commit || got[1] != "fixed.txt" {
		t.Errorf("the commit's parent and files are %q", got)
	}
	if second.base.Commit != "" {
		t.Error("the base was stored again")
	}
	if system := model.messages[0].Content; !strings.Contains(system, "use-tabs") || strings.Contains(system, "use-spaces") {
		t.Errorf("system message = %q", system)
	}
}

// Before anything is paid for, and not in the middle of the work.
func TestAWorkIsPutOffIfItCouldUseMoreThanTheDayHasLeft(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	claim := claimed()
	claim.TokensLeftToday = p.cfg.MaxTokens - 1

	_, err := p.Run(context.Background(), claim, &fakeJournal{})

	if !errors.Is(err, work.ErrDailyLimit) || model.asked != 0 || platform.tasks != 0 {
		t.Errorf("err = %v after %d replies, %d tasks", err, model.asked, platform.tasks)
	}
}

func TestWhatWasUsedCountsForTheWholeWork(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{runsACommand}})
	first := &fakeJournal{}
	if _, err := p.Run(context.Background(), claimed(), first); !errors.Is(err, agent.ErrStepLimit) {
		t.Fatalf("err = %v", err)
	}
	if first.steps != 3 || first.tokens != 3 {
		t.Fatalf("used %d steps and %d tokens", first.steps, first.tokens)
	}
	tasks := platform.tasks

	if _, err := p.Run(context.Background(), again(first), &fakeJournal{}); !errors.Is(err, agent.ErrStepLimit) {
		t.Errorf("err = %v", err)
	}
	if platform.tasks != tasks {
		t.Error("a workspace was made for nothing")
	}

	partly := work.Claim{Work: work.Work{Steps: 1, Tokens: 90}, TokensLeftToday: 10}
	if got, err := p.limitsFor(partly); err != nil || got.Steps != 2 || got.Tokens != 10 {
		t.Errorf("limits = %+v, err = %v", got, err)
	}
	if _, err := p.limitsFor(work.Claim{Work: work.Work{Tokens: 100}}); !errors.Is(err, agent.ErrTokenLimit) {
		t.Errorf("err = %v", err)
	}
}

func TestWorkplacesAreRecordedUntilTheyAreGone(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	journal := &fakeJournal{}
	seen := 0
	p.newEngine = func(job agent.Job) agent.Engine {
		seen = len(journal.places)
		if journal.places["t1"] != "w1" {
			t.Errorf("places = %v", journal.places)
		}
		return agent.New(&scripted{replies: []llm.Response{finishes}}, testContextTokens, job)
	}

	if _, err := p.Run(context.Background(), claimed(), journal); err != nil {
		t.Fatal(err)
	}
	if seen != 1 || len(journal.places) != 0 {
		t.Errorf("%d places during the run, %v after it", seen, journal.places)
	}

	platform.calls = nil
	if err := p.CleanUp(context.Background(), work.Leftover{Place: workplace.Workplace{TaskID: "t9"}}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(platform.calls, ","); got != "CloseTask t9" {
		t.Errorf("calls = %s", got)
	}
}

func TestNoDatabasePasswordIsShown(t *testing.T) {
	cfg := config.Config{DatabaseURL: "postgresql://app:pass-sentinel@db:5432/app"}
	if got := cfg.Redact("failed: postgresql://app:pass-sentinel@db:5432/app and pass-sentinel"); strings.Contains(got, "sentinel") {
		t.Errorf("shown: %s", got)
	}
}

// Only runs in progress stand in the way: they may leave tokens, so the work does not wait for the next day.
func TestAWorkWaitsForTheRunsThatMayUseTheTokensItNeeds(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, platform, _ := newPipeline(t, model)
	claim := claimed()
	claim.TokensLeftToday, claim.TokensReserved = p.cfg.MaxTokens-1, 1

	_, err := p.Run(context.Background(), claim, &fakeJournal{})

	if !errors.Is(err, work.ErrTokensReserved) || model.asked != 0 || platform.tasks != 0 {
		t.Errorf("err = %v after %d replies, %d tasks", err, model.asked, platform.tasks)
	}
}

// A run that lost its lease must not push, and the run that takes the work over ends with one pull request,
// whether or not the earlier one got to push.
func TestAWorkThatIsTakenOverHasOnePullRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		// lostAt is the publishing step at which the first run finds that its lease is gone.
		lostAt int
		pushed bool
	}{
		"before the push": {lostAt: 1},
		"after the push":  {lostAt: 2, pushed: true},
	} {
		t.Run(name, func(t *testing.T) {
			p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes, finishes}})
			first := &fakeJournal{confirm: func(step int) error {
				if step >= tc.lostAt {
					return work.ErrLeaseLost
				}
				return nil
			}}

			_, err := p.Run(context.Background(), claimed(), first)

			if !errors.Is(err, work.ErrLeaseLost) || len(hostOf(p).opened) != 0 || first.publication == nil {
				t.Fatalf("err = %v, opened = %d, publication = %+v", err, len(hostOf(p).opened), first.publication)
			}
			if pushed := strings.Contains(branches(t, p), "run1"); pushed != tc.pushed {
				t.Fatalf("branches = %q", branches(t, p))
			}
			second := claimed()
			second.RunID, second.Base, second.Publication = "r2", first.base, first.publication

			result, err := p.Run(context.Background(), second, &fakeJournal{})

			if err != nil || result.PullRequestURL == "" || len(hostOf(p).opened) != 1 {
				t.Errorf("result = %+v, err = %v, opened = %d", result, err, len(hostOf(p).opened))
			}
		})
	}
}
