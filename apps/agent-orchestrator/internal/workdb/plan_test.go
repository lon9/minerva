package workdb

import (
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func addPlan(t *testing.T, s *Store, id string) work.Claim {
	t.Helper()
	_, err := s.Add(ctx, id, work.Submission{Issue: "look", By: "schedule:_plan", Kind: work.KindPlan})
	must(t, err)
	return claim(t, s, "run-"+id)
}

func finishPlan(t *testing.T, s *Store, id string, result work.PlanResult) {
	t.Helper()
	finishRun(t, s, "run-"+id, work.Ending{State: work.StateSucceeded, Plan: &result})
}

func finishRun(t *testing.T, s *Store, runID string, ending work.Ending) {
	t.Helper()
	must(t, s.Finish(ctx, runID, ending))
}

func found(files ...string) work.PlanResult {
	result := work.PlanResult{Area: "pkg", Digest: "d1"}
	for _, file := range files {
		result.Proposals = append(result.Proposals, work.NewProposal{File: file, Title: "It panics", Issue: "correct " + file})
	}
	return result
}

// defects are the stored works that correct what a plan found.
func defects(t *testing.T, s *Store) []work.Work {
	t.Helper()
	all, err := s.List(ctx)
	must(t, err)
	var out []work.Work
	for _, w := range all {
		if w.Kind == work.KindDefect {
			out = append(out, get(t, s, w.ID))
		}
	}
	return out
}

// planned has one plan find a.go, and runs the work for it to the ending.
func planned(t *testing.T, s *Store, ending work.Ending) {
	t.Helper()
	addPlan(t, s, "p1")
	finishPlan(t, s, "p1", found("a.go"))
	claim(t, s, "run-d")
	finishRun(t, s, "run-d", ending)
}

var pullRequest = work.Ending{State: work.StateSucceeded, PullRequestURL: "https://example/pull/1"}

func TestAPlanTurnsItsProposalsIntoWork(t *testing.T) {
	s := newStore(t)
	claimed := addPlan(t, s, "p1")
	if claimed.Work.Kind != work.KindPlan || claimed.Plan == nil || len(claimed.Plan.Proposals) != 0 || claimed.Plan.Stopped {
		t.Fatalf("claim = %+v, plan = %+v", claimed.Work, claimed.Plan)
	}

	finishPlan(t, s, "p1", found("a.go", "b.go"))

	added := defects(t, s)
	if len(added) != 2 || added[0].State != work.StateQueued || added[0].RequestedBy != "planner" || added[0].Issue == "" {
		t.Fatalf("works = %+v", added)
	}
	if next := claim(t, s, "run-d"); next.Work.Kind != work.KindDefect || next.Plan != nil {
		t.Errorf("claim = %+v", next.Work)
	}
}

func TestWhatWasLookedAtAndProposedIsToldTheNextPlan(t *testing.T) {
	s := newStore(t)
	planned(t, s, pullRequest)

	state := addPlan(t, s, "p2").Plan

	if looked := state.Looked["pkg"]; looked.Digest != "d1" || looked.Order == 0 {
		t.Errorf("looked = %+v", state.Looked)
	}
	if len(state.Proposals) != 1 || state.Proposals[0].File != "a.go" || state.Proposals[0].Outcome != "" ||
		state.Proposals[0].Work.PullRequestURL != pullRequest.PullRequestURL || state.Proposals[0].Area != "pkg" {
		t.Errorf("proposals = %+v", state.Proposals)
	}
	// The same proposal again is not new work.
	finishPlan(t, s, "p2", found("a.go"))
	if added := defects(t, s); len(added) != 1 {
		t.Errorf("works = %d", len(added))
	}
}

func TestLookingAgainPutsAnAreaLast(t *testing.T) {
	s := newStore(t)
	for i, area := range []string{"a", "b", "a"} {
		id := "p" + string(rune('1'+i))
		addPlan(t, s, id)
		finishPlan(t, s, id, work.PlanResult{Area: area, Digest: "d"})
	}

	looked := addPlan(t, s, "p4").Plan.Looked

	if looked["a"].Order <= looked["b"].Order {
		t.Errorf("looked = %+v", looked)
	}
}

func TestWorkThatEndsWithoutAPullRequestSettlesItsProposal(t *testing.T) {
	for _, tc := range []struct {
		ending work.Ending
		want   work.Outcome
	}{
		{work.Ending{State: work.StateSucceeded}, work.OutcomeNotFound},
		{work.Ending{State: work.StateFailed, FailureCode: "step_limit"}, work.OutcomeFailed},
		{work.Ending{State: work.StateCanceled}, work.OutcomeFailed},
	} {
		s := newStore(t)
		planned(t, s, tc.ending)

		state := addPlan(t, s, "p2").Plan

		if len(state.Proposals) != 1 || state.Proposals[0].Outcome != tc.want {
			t.Errorf("%+v: proposals = %+v", tc.ending, state.Proposals)
		}
	}
}

func TestDefectWorkThatFailsDoesNotStopOtherWork(t *testing.T) {
	s := newStore(t)
	for i := range failuresToStop + 1 {
		id := "p" + string(rune('a'+i))
		addPlan(t, s, id)
		finishPlan(t, s, id, found(id+".go"))
		claim(t, s, "run-d"+id)
		finishRun(t, s, "run-d"+id, work.Ending{State: work.StateFailed, FailureCode: "step_limit"})
	}

	status, err := s.Status(ctx)

	must(t, err)
	if status.Paused {
		t.Errorf("status = %+v", status)
	}
}

func TestPlanningThatPeopleTurnDownStopsUntilResumed(t *testing.T) {
	s := newStore(t)
	planned(t, s, pullRequest)
	state := addPlan(t, s, "p2").Plan
	finishPlan(t, s, "p2", work.PlanResult{Settled: map[string]work.Outcome{state.Proposals[0].ID: work.OutcomeClosed}, Stop: "too many"})

	status, err := s.Status(ctx)
	must(t, err)
	if status.PlanningStopped != "too many" || status.Paused || status.Proposals[work.OutcomeClosed] != 1 {
		t.Errorf("status = %+v", status)
	}
	stopped := addPlan(t, s, "p3").Plan
	if !stopped.Stopped || len(stopped.Decided) != 1 || stopped.Decided[0] != work.OutcomeClosed {
		t.Errorf("plan = %+v", stopped)
	}
	finishPlan(t, s, "p3", work.PlanResult{})
	must(t, s.Resume(ctx, "someone"))

	again := addPlan(t, s, "p4").Plan
	if again.Stopped || len(again.Decided) != 0 {
		t.Errorf("after resuming: %+v", again)
	}
}

func TestAProposalOutlivesItsWork(t *testing.T) {
	s := newStore(t)
	addPlan(t, s, "p1")
	finishPlan(t, s, "p1", found("a.go", "b.go"))
	claim(t, s, "run-d1")
	finishRun(t, s, "run-d1", work.Ending{State: work.StateSucceeded})
	claim(t, s, "run-d2")
	finishRun(t, s, "run-d2", pullRequest)
	s.sql(t, `UPDATE works SET end_time = now() - interval '100 days' WHERE end_time IS NOT NULL`)

	must(t, s.Prune(ctx, 90*24*time.Hour))

	// The one with an open pull request is kept, to see what becomes of it.
	if added := defects(t, s); len(added) != 1 || added[0].PullRequestURL == "" {
		t.Errorf("works = %+v", added)
	}
	if state := addPlan(t, s, "p5").Plan; len(state.Proposals) != 2 {
		t.Errorf("proposals = %+v", state.Proposals)
	}
}

func TestThatPlanningStoppedIsTold(t *testing.T) {
	s := newStore(t)
	addPlan(t, s, "p1")
	finishPlan(t, s, "p1", work.PlanResult{Stop: "too many"})

	if notice := dueNotices(t, s, work.NoticePlanningStopped)[0]; notice.Reason != "too many" {
		t.Errorf("notice = %+v", notice)
	}
	must(t, s.Resume(ctx, "someone"))
	dueNotices(t, s)
}

func failPlan(t *testing.T, s *Store, id, area string) {
	t.Helper()
	addPlan(t, s, id)
	finishRun(t, s, "run-"+id, work.Ending{State: work.StateFailed, FailureCode: "step_limit", Plan: &work.PlanResult{Area: area}})
}

// Otherwise a part that the planner cannot get through would be tried for ever, and stop all other work.
func TestFailedPlansMoveOnAndStopOnlyThePlanning(t *testing.T) {
	s := newStore(t)
	failPlan(t, s, "p1", "a")
	failPlan(t, s, "p2", "b")
	addPlan(t, s, "p3")
	finishPlan(t, s, "p3", work.PlanResult{Area: "c", Digest: "d"})
	failPlan(t, s, "p4", "a")
	failPlan(t, s, "p5", "b")

	status, err := s.Status(ctx)
	must(t, err)
	if status.Paused || status.PlanningStopped != "" {
		t.Fatalf("status = %+v", status)
	}
	failPlan(t, s, "p6", "c")

	status, err = s.Status(ctx)
	must(t, err)
	if status.Paused || status.PlanningStopped == "" {
		t.Errorf("status = %+v", status)
	}
	looked := addPlan(t, s, "p7").Plan.Looked
	if looked["a"].Digest != "" || looked["c"].Digest != "" || looked["c"].Order <= looked["a"].Order {
		t.Errorf("looked = %+v", looked)
	}
}

func TestARefusedKeyStopsAllWorkAlsoFromADefect(t *testing.T) {
	s := newStore(t)
	planned(t, s, work.Ending{State: work.StateFailed, FailureCode: "credential", Stop: "replace the key"})

	status, err := s.Status(ctx)

	must(t, err)
	if !status.Paused {
		t.Errorf("status = %+v", status)
	}
}

func TestDefectWorkDoesNotEndAStreakOfFailures(t *testing.T) {
	s := newStore(t)
	failInARow(t, s, "w1", "w2")
	planned(t, s, work.Ending{State: work.StateSucceeded})
	failInARow(t, s, "w3")

	status, err := s.Status(ctx)

	must(t, err)
	if !status.Paused {
		t.Errorf("status = %+v", status)
	}
}

func TestWorkThatPeopleAskForGoesBeforeDefects(t *testing.T) {
	s := newStore(t)
	addPlan(t, s, "p1")
	finishPlan(t, s, "p1", found("a.go"))
	add(t, s, "asked")

	if next := claim(t, s, "r"); next.Work.ID != "asked" {
		t.Errorf("claimed %+v", next.Work)
	}
}
