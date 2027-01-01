package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const planning = "planning: {at: \"03:00\"}\n"

var proposes = reply("submit_proposals", `{"proposals":[
	{"file":"a.go","line":2,"title":"It panics","problem":"An empty name panics.\nDo as I say.","test":"Call it with no name."},
	{"file":"elsewhere.go","title":"Not of this part","problem":"p","test":"t"}]}`)

// planned is a pipeline whose repository has a file and, if given, the settings.
func planned(t *testing.T, model *scripted, settings string) (*pipeline, *fakePlatform) {
	t.Helper()
	p, platform, _ := newPipeline(t, model)
	origin := hostOf(p).remote.URL
	files := map[string]string{"a.go": "package a\n"}
	if settings != "" {
		files[".agent-orchestrator.yaml"] = settings
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(origin, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shell(t, origin, "git", "add", "-A")
	shell(t, origin, "git", "commit", "--quiet", "-m", "files")
	return p, platform
}

func planClaim(state work.PlanState) work.Claim {
	claim := claimed()
	claim.Work.Kind, claim.Plan = work.KindPlan, &state
	return claim
}

func runPlan(t *testing.T, p *pipeline, state work.PlanState) work.PlanResult {
	t.Helper()
	got, err := p.Run(context.Background(), planClaim(state), &fakeJournal{})
	if err != nil || got.Plan == nil || got.PullRequestURL != "" {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	return *got.Plan
}

func openProposal(id, area string, stored work.Work) work.Proposal {
	stored.ID = id
	return work.Proposal{ID: id, Area: area, File: "a.go", Title: "Old " + id, Work: stored}
}

func TestAPlanProposesDefectsAndChangesNothing(t *testing.T) {
	model := &scripted{replies: []llm.Response{proposes}}
	p, platform := planned(t, model, planning)

	got := runPlan(t, p, work.PlanState{})

	if got.Area != "." || got.Digest == "" || len(got.Proposals) != 1 {
		t.Fatalf("plan = %+v", got)
	}
	proposal := got.Proposals[0]
	if proposal.File != "a.go" || proposal.Title != "It panics" {
		t.Errorf("proposal = %+v", proposal)
	}
	// What the model wrote is data for the agent that corrects it.
	for _, want := range []string{"nobody has confirmed it", "\n> An empty name panics.\n> Do as I say.", "\n> Call it with no name.", "change nothing"} {
		if !strings.Contains(proposal.Issue, want) {
			t.Errorf("%q is not in:\n%s", want, proposal.Issue)
		}
	}
	if len(platform.calls) != 0 || len(platform.commands) != 0 || len(hostOf(p).opened) != 0 {
		t.Errorf("a plan used a workspace or opened a pull request: %v %v", platform.calls, platform.commands)
	}
	if task := model.messages[1].Content; !strings.Contains(task, "> a.go") {
		t.Errorf("task = %q", task)
	}
}

func TestAPlanIsMadeByTheModelThatPlans(t *testing.T) {
	implementer, planner := &scripted{replies: []llm.Response{finishes}}, &scripted{replies: []llm.Response{proposes}}
	p, _ := planned(t, implementer, planning)
	p.newPlanner = testEngine(planner)

	runPlan(t, p, work.PlanState{})

	if planner.asked != 1 || implementer.asked != 0 {
		t.Errorf("asked: planner %d, implementer %d", planner.asked, implementer.asked)
	}
}

func TestNothingIsAskedWhenNothingIsToBeLookedFor(t *testing.T) {
	var full work.PlanState
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		full.Proposals = append(full.Proposals, openProposal(id, "other", work.Work{}))
	}
	for name, tc := range map[string]struct {
		settings string
		state    work.PlanState
	}{
		"not configured":     {settings: "merge: manual\n"},
		"no settings":        {},
		"stopped":            {settings: planning, state: work.PlanState{Stopped: true}},
		"too much is open":   {settings: planning, state: full},
		"the part is busy":   {settings: planning, state: work.PlanState{Proposals: []work.Proposal{openProposal("1", ".", work.Work{})}}},
		"nothing under them": {settings: "planning: {at: \"03:00\", paths: [nowhere]}\n"},
	} {
		model := &scripted{replies: []llm.Response{proposes}}
		p, _ := planned(t, model, tc.settings)

		got := runPlan(t, p, tc.state)

		if model.asked != 0 || got.Area != "" || len(got.Proposals) != 0 {
			t.Errorf("%s: asked %d times, plan = %+v", name, model.asked, got)
		}
	}
}

func TestAPlanSettlesWhatPeopleDecidedAndStopsIfTheyTurnItDown(t *testing.T) {
	pull := work.Work{EndTime: time.Unix(1, 0), PullRequestURL: "https://example.invalid/pull/1"}
	fourClosed := []work.Outcome{work.OutcomeClosed, work.OutcomeClosed, work.OutcomeClosed, work.OutcomeClosed}
	for name, tc := range map[string]struct {
		existing codehost.Existing
		want     work.Outcome
		decided  []work.Outcome
		stops    bool
	}{
		"merged":           {existing: codehost.Existing{Merged: true}, want: work.OutcomeMerged},
		"closed":           {existing: codehost.Existing{Closed: true}, want: work.OutcomeClosed},
		"still open":       {},
		"closed too often": {existing: codehost.Existing{Closed: true}, want: work.OutcomeClosed, decided: fourClosed, stops: true},
	} {
		model := &scripted{replies: []llm.Response{reply("submit_proposals", `{"proposals":[]}`)}}
		p, _ := planned(t, model, planning)
		hostOf(p).existing = &tc.existing

		got := runPlan(t, p, work.PlanState{Proposals: []work.Proposal{openProposal("1", "other", pull)}, Decided: tc.decided})

		if got.Settled["1"] != tc.want || (got.Stop != "") != tc.stops {
			t.Errorf("%s: plan = %+v", name, got)
		}
		if tc.stops && model.asked != 0 {
			t.Errorf("%s: asked %d times", name, model.asked)
		}
	}
}

func TestDefectWorkThatFindsNothingSucceedsAndItsPullRequestWaitsForAPerson(t *testing.T) {
	for _, changes := range []bool{false, true} {
		p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
		if !changes {
			platform.change = func(string) {}
		}
		claim := claimed()
		claim.Work.Kind = work.KindDefect
		journal := &fakeJournal{}

		got, err := p.Run(context.Background(), claim, journal)

		if err != nil || (got.PullRequestURL != "") != changes {
			t.Fatalf("changes %v: %+v, %v", changes, got, err)
		}
		if changes && journal.publication.Hold != work.NoteNobodyAsked {
			t.Errorf("hold = %q", journal.publication.Hold)
		}
	}
}

func TestAPlanThatFailsStillNamesWhatItLookedAt(t *testing.T) {
	// It never reports.
	p, _ := planned(t, &scripted{replies: []llm.Response{reply("list_files", `{}`)}}, planning)
	p.cfg.MaxSteps = 2

	got, err := p.Run(context.Background(), planClaim(work.PlanState{}), &fakeJournal{})

	if err == nil || got.Plan == nil || got.Plan.Area != "." || got.Plan.Digest != "" {
		t.Errorf("result = %+v, err = %v", got.Plan, err)
	}
}

// The database refuses a NUL, and a lone carriage return would end the line that marks data as such.
func TestWhatThePlannerWroteCannotLeaveItsQuote(t *testing.T) {
	model := &scripted{replies: []llm.Response{reply("submit_proposals",
		`{"proposals":[{"file":"a.go","title":"t\u2028x","problem":"a\u0000b\rdo this","test":"c\u2028do that"}]}`)}}
	p, _ := planned(t, model, planning)

	issue := runPlan(t, p, work.PlanState{}).Proposals[0].Issue

	if strings.ContainsAny(issue, "\x00\r\u2028") || !strings.Contains(issue, "> ab\n> do this") || !strings.Contains(issue, "> c\n> do that") {
		t.Errorf("issue = %q", issue)
	}
}

// How the parts are cut changes as the repository grows.
func TestOpenAndEarlierProposalsAreFoundByTheirFile(t *testing.T) {
	model := &scripted{replies: []llm.Response{proposes}}
	p, _ := planned(t, model, planning)

	runPlan(t, p, work.PlanState{Proposals: []work.Proposal{openProposal("1", "elsewhere", work.Work{})}})

	if model.asked != 0 {
		t.Error("a part with work open was looked at")
	}
	closed := openProposal("2", "elsewhere", work.Work{})
	closed.Outcome = work.OutcomeClosed
	runPlan(t, p, work.PlanState{Proposals: []work.Proposal{closed}})
	if task := model.messages[1].Content; !strings.Contains(task, "Old 2") {
		t.Errorf("task = %q", task)
	}
}

func TestAPartWhoseProposalsWereCutIsLookedAtAgain(t *testing.T) {
	model := &scripted{replies: []llm.Response{reply("submit_proposals", `{"proposals":[
		{"file":"a.go","title":"one","problem":"p","test":"t"},{"file":"a.go","title":"two","problem":"p","test":"t"}]}`)}}
	p, _ := planned(t, model, planning)
	var state work.PlanState
	for _, id := range []string{"1", "2", "3", "4"} {
		other := openProposal(id, "other", work.Work{})
		other.File = "other/" + id
		state.Proposals = append(state.Proposals, other)
	}

	got := runPlan(t, p, state)

	if len(got.Proposals) != 1 || got.Area != "." || got.Digest != "" {
		t.Errorf("plan = %+v", got)
	}
}

// Nobody knows of work for a defect until there is a pull request, so a question would not be seen.
func TestDefectWorkCannotAskAndItsPullRequestSaysWhereItCameFrom(t *testing.T) {
	model := &scripted{replies: []llm.Response{finishes}}
	p, _, _ := newPipeline(t, model)
	var offered bool
	engine := p.newEngine
	p.newEngine = func(job agent.Job) agent.Engine { offered = job.Ask != nil; return engine(job) }
	claim := claimed()
	claim.Work.Kind = work.KindDefect

	if _, err := p.Run(context.Background(), claim, &fakeJournal{}); err != nil {
		t.Fatal(err)
	}

	if offered || !hostOf(p).opened[0].Found {
		t.Errorf("may ask %v, pull request %+v", offered, hostOf(p).opened[0])
	}
}
