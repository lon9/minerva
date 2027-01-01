package workdb

import (
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func TestARefactoringThatAPlanProposedIsWorkThatDoesNotStopOtherWork(t *testing.T) {
	s := newStore(t)
	addPlan(t, s, "p1")
	result := found("a.go", "a.go")
	result.Proposals[1].Kind = work.KindRefactor

	finishPlan(t, s, "p1", result)

	// The same file and title as the defect: still work of its own.
	all, err := s.List(ctx)
	must(t, err)
	kinds := map[work.Kind]int{}
	for _, w := range all {
		kinds[w.Kind]++
	}
	if kinds[work.KindDefect] != 1 || kinds[work.KindRefactor] != 1 {
		t.Fatalf("works = %v", kinds)
	}
	for _, id := range []string{"run-r1", "run-r2"} {
		claim(t, s, id)
		finishRun(t, s, id, work.Ending{State: work.StateFailed, Error: "too large", FailureCode: work.FailureRefused})
	}
	status, err := s.Status(ctx)
	must(t, err)
	if status.Paused || status.PlanningStopped != "" {
		t.Errorf("status = %+v", status)
	}
}
