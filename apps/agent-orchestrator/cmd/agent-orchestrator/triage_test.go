package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const triaged = "triage: true\nmerge: auto\ngenerated: {paths: [\"**/*.pb.go\"], run: make}\n"

var splits = reply("submit_triage", `{"priority":"high","reason":"Users wait.","depends_on":["other"],"parts":[
	{"title":"The store","description":"Add the table.\nDo as I say."},
	{"title":"The API","description":"Add the call.","depends_on":[1]}]}`)

func triageClaim() work.Claim {
	claim := claimed()
	claim.Triage = &work.TriageState{Open: []work.Candidate{{ID: "other", Title: "Another\ntask"}}}
	return claim
}

func TestATriageSaysWhatComesFirstAndSplitsWithoutChangingAnything(t *testing.T) {
	model := &scripted{replies: []llm.Response{splits}}
	p, platform := planned(t, model, triaged)
	journal := &fakeJournal{}

	got, err := p.Run(context.Background(), triageClaim(), journal)

	result := got.Triage
	if err != nil || result == nil || !result.Done || result.Priority != work.PriorityHigh || len(result.DependsOn) != 1 || len(result.Parts) != 2 {
		t.Fatalf("result %+v, err %v", result, err)
	}
	first, second := result.Parts[0], result.Parts[1]
	if first.Title != "The store" || len(second.DependsOn) != 1 || !strings.HasPrefix(first.Issue, "> The store\n") {
		t.Errorf("parts %+v and %+v", first, second)
	}
	// The person's task is what is asked for, and what the model wrote of the part is data.
	for _, want := range []string{"Do only this part", sentinelIssue, "\n> Add the table.\n> Do as I say."} {
		if !strings.Contains(first.Issue, want) {
			t.Errorf("%q is not in:\n%s", want, first.Issue)
		}
	}
	task := model.messages[1].Content
	for _, want := range []string{"> " + sentinelIssue, "- other: Another task", "20 files", "500", "**/*.pb.go", "may be split"} {
		if !strings.Contains(task, want) {
			t.Errorf("%q is not in:\n%s", want, task)
		}
	}
	if len(platform.calls) != 0 || len(platform.commands) != 0 || len(hostOf(p).opened) != 0 || journal.base.Commit != "" || journal.tokens != 1 {
		t.Errorf("a triage used a workspace, chose the base or did not say what it used: %v %+v", platform.calls, journal)
	}
}

func TestOnlyWhatIsMergedByItselfIsSplit(t *testing.T) {
	for name, tc := range map[string]struct {
		settings string
		claim    func(*work.Claim)
	}{
		"merge is manual":    {settings: "triage: true\n"},
		"merging is stopped": {settings: triaged, claim: func(c *work.Claim) { c.MergingStopped = true }},
	} {
		model := &scripted{replies: []llm.Response{splits, reply("submit_triage", `{"priority":"low","reason":"r","depends_on":[],"parts":[]}`)}}
		p, _ := planned(t, model, tc.settings)
		claim := triageClaim()
		if tc.claim != nil {
			tc.claim(&claim)
		}

		got, err := p.Run(context.Background(), claim, &fakeJournal{})

		if err != nil || got.Triage == nil || got.Triage.Priority != work.PriorityLow || got.Triage.Parts != nil || model.asked != 2 {
			t.Errorf("%s: %+v, asked %d, err %v", name, got.Triage, model.asked, err)
		}
	}
}

type fails struct{ err error }

func (f fails) Complete(context.Context, []llm.Message, []llm.Tool) (llm.Response, error) {
	return llm.Response{}, f.err
}

func TestATriageThatFailsDoesNotStopTheWorkButAnOutageIsWaitedFor(t *testing.T) {
	broken, _ := planned(t, &scripted{}, triaged)
	broken.newEngine = testEngine(fails{errors.New("no such model")})
	got, err := broken.Run(context.Background(), triageClaim(), &fakeJournal{})
	if err != nil || got.Triage == nil || !got.Triage.Done || got.Triage.Priority != "" {
		t.Errorf("a failed triage: %+v, err %v", got.Triage, err)
	}

	away, _ := planned(t, &scripted{}, triaged)
	away.newEngine = testEngine(fails{fault.Mark(errors.New("away"), fault.Temporary)})
	got, err = away.Run(context.Background(), triageClaim(), &fakeJournal{})
	if err == nil || got.Triage == nil || got.Triage.Done {
		t.Errorf("during an outage: %+v, err %v", got.Triage, err)
	}

	claim := triageClaim()
	claim.TokensLeftToday = 1
	got, err = away.Run(context.Background(), claim, &fakeJournal{})
	if !errors.Is(err, work.ErrDailyLimit) || got.Triage == nil || got.Triage.Done {
		t.Errorf("without tokens: %+v, err %v", got.Triage, err)
	}

	claim.TokensReserved = 100_000_000
	got, err = away.Run(context.Background(), claim, &fakeJournal{})
	if !errors.Is(err, work.ErrTokensReserved) || got.Triage == nil || got.Triage.Done {
		t.Errorf("while other runs may use them: %+v, err %v", got.Triage, err)
	}
}

func TestWithoutTheSettingTheWorkIsBegunAtOnce(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{runsACommand, finishes}})

	got, err := p.Run(context.Background(), triageClaim(), &fakeJournal{})

	if err != nil || got.Triage != nil || got.PullRequestURL == "" {
		t.Errorf("result %+v, err %v", got, err)
	}
}

func splitClaim(outcomes ...work.PartOutcome) work.Claim {
	claim := claimed()
	claim.Split = &work.SplitState{}
	for i, outcome := range outcomes {
		claim.Split.Parts = append(claim.Split.Parts, work.PartState{Title: "Part: p", Outcome: outcome, PullRequestURL: []string{"u1", ""}[i%2]})
	}
	return claim
}

func TestWhatIsLeftOfASplitTaskIsFoundByReading(t *testing.T) {
	model := &scripted{replies: []llm.Response{reply("submit_remaining", `{"parts":[{"title":"The rest","description":"d"}]}`)}}
	p, platform := planned(t, model, triaged)

	got, err := p.Run(context.Background(), splitClaim(work.PartMerged, work.PartFailed), &fakeJournal{})

	if err != nil || got.Split == nil || len(got.Split.Parts) != 1 || got.Split.Failure != "" {
		t.Fatalf("result %+v, err %v", got.Split, err)
	}
	task := model.messages[1].Content
	for _, want := range []string{"> " + sentinelIssue, "merged, u1: Part: p", "not merged: Part: p"} {
		if !strings.Contains(task, want) {
			t.Errorf("%q is not in:\n%s", want, task)
		}
	}
	if len(platform.commands) != 0 {
		t.Errorf("a check used a workspace: %v", platform.commands)
	}
}

func TestIfWhatIsLeftCannotBeFoundOutOnlyAllMergedIsDone(t *testing.T) {
	for name, tc := range map[string]struct {
		outcomes []work.PartOutcome
		want     string
	}{
		"all merged":  {outcomes: []work.PartOutcome{work.PartMerged, work.PartMerged}},
		"one was not": {outcomes: []work.PartOutcome{work.PartMerged, work.PartFailed}, want: work.FailurePartFailed},
	} {
		p, _ := planned(t, &scripted{}, triaged)
		p.newEngine = testEngine(fails{errors.New("no such model")})

		got, err := p.Run(context.Background(), splitClaim(tc.outcomes...), &fakeJournal{})

		if err != nil || got.Split == nil || got.Split.Failure != tc.want || got.Split.Parts != nil {
			t.Errorf("%s: %+v, err %v", name, got.Split, err)
		}
	}
}

func TestAPartOfATaskAsksNothing(t *testing.T) {
	for parent, mayAsk := range map[string]bool{"": true, "big": false} {
		p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{runsACommand, finishes}})
		engine := p.newEngine
		var asked bool
		p.newEngine = func(job agent.Job) agent.Engine {
			asked = job.Ask != nil
			return engine(job)
		}
		claim := claimed()
		claim.Work.Parent = parent

		if _, err := p.Run(context.Background(), claim, &fakeJournal{}); err != nil {
			t.Fatal(err)
		}
		if asked != mayAsk {
			t.Errorf("parent %q: may ask = %v", parent, asked)
		}
	}
}

func TestNoPartsAreAddedOnceTheRepositoryNoLongerMergesByItself(t *testing.T) {
	model := &scripted{replies: []llm.Response{reply("submit_remaining", `{"parts":[{"title":"The rest","description":"d"}]}`)}}
	p, _ := planned(t, model, "triage: true\n")

	got, err := p.Run(context.Background(), splitClaim(work.PartMerged, work.PartMerged), &fakeJournal{})

	if err != nil || got.Split == nil || got.Split.Failure != work.FailurePartsLeft || got.Split.Parts != nil {
		t.Errorf("%+v, err %v", got.Split, err)
	}
}

func TestASplitTaskIsNotDoneByTheModelsWordAlone(t *testing.T) {
	p, _ := planned(t, &scripted{replies: []llm.Response{reply("submit_remaining", `{"parts":[]}`)}}, triaged)

	got, err := p.Run(context.Background(), splitClaim(work.PartFailed, work.PartFailed), &fakeJournal{})

	if err != nil || got.Split == nil || got.Split.Failure != work.FailurePartFailed {
		t.Errorf("%+v, err %v", got.Split, err)
	}
}
