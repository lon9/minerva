package work

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func marked(numbers ...int) (issues []codehost.Issue) {
	for _, number := range numbers {
		issues = append(issues, codehost.Issue{Number: number, Mark: "m" + string(rune('0'+number)), MarkedBy: "octo"})
	}
	return issues
}

func TestAMarkedIssueBecomesWork(t *testing.T) {
	t.Parallel()
	// 1 is not new, 2 was taken back since the list, and 3 cannot be read.
	store := &fakeStore{notNew: []int{1}}
	start(t, store, runner{run: succeed, issues: func() ([]codehost.Issue, error) { return marked(1, 2, 3, 4), nil },
		issue: func(number int) (codehost.Issue, error) {
			switch number {
			case 2:
				return codehost.Issue{}, codehost.ErrIssueNotReady
			case 3:
				return codehost.Issue{}, errors.New("not complete")
			}
			issue := marked(number)[0]
			issue.Title, issue.Body = "Fix\u200b it", "The secret\u202e is out.\n"
			return issue, nil
		}}, Options{})

	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })

	want := Submission{Issue: "Fix it\n\nThe [redacted] is out.", By: "github:octo", IssueNumber: 4, IssueMark: "m4"}
	store.set(func() {
		if len(store.added) != 1 || store.added[0].Issue != want.Issue || store.added[0].By != want.By ||
			store.added[0].IssueNumber != want.IssueNumber || store.added[0].IssueMark != want.IssueMark || store.added[0].Key != "" {
			t.Errorf("added = %+v", store.added)
		}
	})
}

// The rest is found again at the next look, because nothing was recorded.
func TestAFullQueueEndsTheRound(t *testing.T) {
	t.Parallel()
	store := &fakeStore{addErr: ErrFull}
	var read atomic.Int32
	m := &Manager{store: store, ctx: t.Context(), options: Options{Redact: strings.Clone}, runner: runner{
		issues: func() ([]codehost.Issue, error) { return marked(1, 2), nil },
		issue:  func(number int) (codehost.Issue, error) { read.Add(1); return marked(number)[0], nil },
	}}

	if wait := m.intake(); wait != intakeInterval || read.Load() != 1 {
		t.Errorf("wait = %v, read = %d", wait, read.Load())
	}
	store.addErr = ErrTaken
	if m.intake(); read.Load() != 3 {
		t.Errorf("read = %d: one that is taken keeps the others out", read.Load())
	}
}

func TestOneIssueThatCannotBeReadKeepsNoOtherOut(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	var read atomic.Int32
	m := &Manager{store: store, ctx: t.Context(), wake: make(chan struct{}, 1), options: Options{Redact: strings.Clone}, runner: runner{
		issues: func() ([]codehost.Issue, error) { return marked(1, 2, 3), nil },
		issue: func(number int) (codehost.Issue, error) {
			read.Add(1)
			issue := marked(number)[0]
			issue.Rewritten = number == 2
			if number == 1 {
				return codehost.Issue{}, fault.Mark(errors.New("x"), fault.Temporary)
			}
			return issue, nil
		},
	}}

	m.intake()

	// Nor is one taken in whose text the person has not seen.
	if len(store.added) != 1 || store.added[0].IssueNumber != 3 {
		t.Errorf("added = %+v", store.added)
	}

	m.runner = runner{
		issues: func() ([]codehost.Issue, error) { return marked(1, 2, 3, 4, 5), nil },
		issue: func(int) (codehost.Issue, error) {
			read.Add(1)
			return codehost.Issue{}, fault.Mark(errors.New("x"), fault.Credential)
		},
	}
	read.Store(0)
	if wait := m.intake(); wait != intakeRetry || read.Load() != maxIntakeFailures {
		t.Errorf("wait = %v, read = %d", wait, read.Load())
	}
}

func TestIssuesThatCannotBeReadStopNoWork(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err  error
		want time.Duration
	}{
		"away":       {fault.Mark(errors.New("x"), fault.Temporary), intakeInterval},
		"permission": {fault.Mark(errors.New("x"), fault.Credential), intakeRetry},
		"other":      {errors.New("x"), intakeRetry},
	} {
		m := &Manager{store: &fakeStore{}, ctx: t.Context(), options: Options{Redact: strings.Clone}, runner: runner{
			issues: func() ([]codehost.Issue, error) { return nil, c.err },
		}}
		if got := m.intake(); got != c.want {
			t.Errorf("%s: wait = %v, want %v", name, got, c.want)
		}
	}

	store := &fakeStore{issues: []string{"issue"}}
	start(t, store, runner{run: succeed, issues: func() ([]codehost.Issue, error) {
		return nil, fault.Mark(errors.New("x"), fault.Credential)
	}}, Options{})
	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
	if got := store.ended()[0]; got.State != StateSucceeded || got.Stop != "" {
		t.Errorf("ending = %+v", got)
	}
}

// After the database was restored, the run has to find the branch of the first time.
func TestAMarkAlwaysGivesTheSameID(t *testing.T) {
	t.Parallel()
	ids := []string{markedID("a"), markedID("b"), markedID("a")}
	if ids[0] != ids[2] || ids[0] == ids[1] || len(ids[0]) != len(newID()) || slices.Contains(ids, "") {
		t.Errorf("ids = %q", ids)
	}
}
