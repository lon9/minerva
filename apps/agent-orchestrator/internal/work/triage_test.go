package work

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func TestHowATriageAndACheckEndTheirRun(t *testing.T) {
	m := &Manager{ctx: context.Background(), options: Options{
		Redact:      func(s string) string { return strings.ReplaceAll(s, "secret", "[redacted]") },
		FailureCode: func(error) string { return "other" },
	}}
	outage := fault.Mark(errors.New("away"), fault.Temporary)
	for name, tc := range map[string]struct {
		result Result
		err    error
		want   Ending
	}{
		"a triage": {
			result: Result{Triage: &TriageResult{Done: true, Reason: "secret", Parts: []NewPart{{Title: "secret", Issue: "a\x00secret"}}}},
			want: Ending{State: StateQueued, Triage: &TriageResult{Done: true, Reason: "[redacted]",
				Parts: []NewPart{{Title: "[redacted]", Issue: "a[redacted]"}}}},
		},
		"a triage that an outage cut off": {
			result: Result{Triage: &TriageResult{}}, err: outage,
			want: Ending{State: StateWaiting, WaitFor: WaitingForService, Delay: outageDelay, FailureCode: "outage", Error: "away", Triage: &TriageResult{}},
		},
		"nothing is left": {
			result: Result{Split: &SplitResult{}},
			want:   Ending{State: StateSucceeded, Merged: true, Split: &SplitResult{}},
		},
		"parts are left": {
			result: Result{Split: &SplitResult{Parts: []NewPart{{Title: "t", Issue: "secret"}}}},
			want:   Ending{State: StateWaiting, WaitFor: WaitingForChildren, Split: &SplitResult{Parts: []NewPart{{Title: "t", Issue: "[redacted]"}}}},
		},
		"it cannot be told": {
			result: Result{Split: &SplitResult{Failure: FailurePartFailed}},
			want: Ending{State: StateFailed, FailureCode: FailurePartFailed, Error: "what was split is not done",
				Split: &SplitResult{Failure: FailurePartFailed}},
		},
	} {
		if got := m.ending(context.Background(), tc.result, tc.err); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v (%+v), want %+v", name, got, got.Triage, tc.want)
		}
	}
}

func TestWhatASplitTaskAndItsPartsComeToIsToldOnItsIssue(t *testing.T) {
	part := Delivery{Kind: DeliveryResult, Work: Work{ParentIssue: 7, PullRequestURL: "https://host/pull/9", State: StateSucceeded}}
	if got := part.thread(); got != 7 {
		t.Errorf("a part is told on %d", got)
	}
	parts := []Part{{PullRequestURL: "https://host/pull/1", Merged: true}, {PullRequestURL: "https://host/pull/2"}, {State: StateCanceled}}

	done := Delivery{Kind: DeliveryResult, Work: Work{IssueNumber: 7, State: StateSucceeded, Parts: parts}}.comment()
	failed := Delivery{Kind: DeliveryResult, Work: Work{IssueNumber: 7, State: StateFailed, FailureCode: FailurePartClosed, Parts: parts}}.comment()

	for _, want := range []string{"all done", "pull/1 (merged)", "pull/2 (not merged)"} {
		if !strings.Contains(done.Lead, want) {
			t.Errorf("%q is not in: %s", want, done.Lead)
		}
	}
	if !strings.Contains(failed.Lead, "a person closed the pull request of a part, or canceled a part") || strings.Contains(done.Lead, "Its pull request") {
		t.Errorf("failed: %s", failed.Lead)
	}
}
