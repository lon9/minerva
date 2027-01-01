package work

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
)

func aboutQuestion() Delivery {
	return Delivery{ID: "q", Kind: DeliveryQuestion, Number: 2, Again: true, Time: time.Unix(5, 0), Work: Work{
		ID: "w7", IssueNumber: 7, Deadline: time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC),
		Questions: []Asked{{Number: 1, Text: "old"}, {Number: 2, Text: "A or B?"}},
	}}
}

// The run that comes next can take an hour.
func TestWhatIsDueIsWrittenBeforeTheNextRun(t *testing.T) {
	t.Parallel()
	result := Delivery{ID: "r", Kind: DeliveryResult, Work: Work{ID: "w8", IssueNumber: 8, State: StateSucceeded, PullRequestURL: "https://pr"}}
	store := &fakeStore{issues: []string{"next"}, deliveries: []Delivery{aboutQuestion(), result}}
	written := make(chan codehost.Comment, 2)
	start(t, store, runner{run: succeed, comment: func(c codehost.Comment) (int64, error) {
		if len(store.ended()) > 0 {
			t.Error("written after the run")
		}
		written <- c
		return int64(len(written)) + 40, nil
	}}, Options{})

	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })

	store.set(func() {
		if len(written) != 2 || fmt.Sprint(store.delivered) != "map[q:41 r:42]" {
			t.Fatalf("%d written, delivered = %v", len(written), store.delivered)
		}
	})
	q := <-written
	if q.ID != "q" || q.Issue != 7 || q.Quote != "A or B?" || !q.Again || !q.Time.Equal(time.Unix(5, 0)) ||
		!strings.Contains(q.Text, "2027-01-02 03:04 UTC") || !strings.Contains(q.Text, "w7") || !strings.Contains(q.Text, "secret") {
		t.Errorf("question = %+v", q)
	}
	if r := <-written; r.Issue != 8 || r.Quote != "" || !strings.Contains(r.Lead+r.Text, "https://pr") {
		t.Errorf("result = %+v", r)
	}
}

func TestACommentThatCannotBeWrittenStopsNothing(t *testing.T) {
	t.Parallel()
	store := &fakeStore{issues: []string{"issue"}, deliveries: []Delivery{aboutQuestion()}}
	start(t, store, runner{run: succeed, comment: func(codehost.Comment) (int64, error) {
		return 0, fault.Mark(errors.New("not accessible"), fault.Credential)
	}}, Options{})

	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
	store.set(func() {
		if len(store.delivered) != 0 || store.endings[0].Stop != "" {
			t.Errorf("delivered = %v, ending = %+v", store.delivered, store.endings[0])
		}
	})
}

func TestACommentOnAnIssueThatIsGoneIsGivenUp(t *testing.T) {
	t.Parallel()
	gone, other := aboutQuestion(), aboutQuestion()
	other.ID, other.Work.IssueNumber = "other", 9
	store := &fakeStore{deliveries: []Delivery{gone, other}}
	start(t, store, runner{comment: func(c codehost.Comment) (int64, error) {
		if c.Issue == 7 {
			return 0, fmt.Errorf("%w: moved", codehost.ErrIssueGone)
		}
		return 3, nil
	}}, Options{})

	waitFor(t, "both", func() (done bool) {
		store.set(func() { done = fmt.Sprint(store.delivered) == "map[other:3 q:0]" })
		return done
	})
}

func TestRepliesAnswerTheQuestion(t *testing.T) {
	t.Parallel()
	store := &fakeStore{open: []OpenQuestion{
		{WorkID: "w1", Number: 1, Issue: 1, Comment: 10}, {WorkID: "w2", Number: 2, Issue: 2, Comment: 20}, {WorkID: "w3", Number: 3, Issue: 3, Comment: 30},
	}}
	start(t, store, runner{run: succeed, replies: func(issue int, after int64) ([]codehost.Reply, error) {
		switch {
		case after != int64(issue)*10:
			t.Errorf("issue %d after %d", issue, after)
		case issue == 1:
			return nil, errors.New("cannot be read")
		case issue == 3:
			return []codehost.Reply{{ID: 31, By: "octo", Text: "B, with the secret"}, {ID: 32, By: "cat", Text: "and C"}, {ID: 33, By: "octo", Text: "yes"}}, nil
		}
		return nil, nil
	}}, Options{})

	// Being answered, the work goes on.
	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
	store.set(func() {
		if !slices.Equal(store.answers, []string{"w3|3|B, with the [redacted]\n\nand C\n\nyes|github:octo, github:cat"}) {
			t.Errorf("answers = %q", store.answers)
		}
		// What could not be read may hold an answer.
		if !slices.Equal(store.heard, []string{"w2"}) {
			t.Errorf("heard = %q", store.heard)
		}
	})
}

func TestRepliesAreNotAskedForAllTheTime(t *testing.T) {
	t.Parallel()
	store := &fakeStore{open: []OpenQuestion{{WorkID: "w1", Number: 1, Issue: 1, Comment: 10}}}
	var asked atomic.Int32
	start(t, store, runner{replies: func(int, int64) ([]codehost.Reply, error) { asked.Add(1); return nil, nil }}, Options{})
	waitFor(t, "more rounds", func() bool { return store.rounds() > 4 })
	if asked.Load() != 1 {
		t.Errorf("asked %d times", asked.Load())
	}
}

func TestAnAnswerHasALimit(t *testing.T) {
	t.Parallel()
	text, _ := answerOf([]codehost.Reply{{By: "octo", Text: strings.Repeat("あ", maxAnswerBytes)}})
	if len(text) > maxAnswerBytes || len(text) < maxAnswerBytes-3 || !strings.HasSuffix(text, "あ") {
		t.Errorf("%d bytes", len(text))
	}
}

func TestAResultSaysWhatBecameOfTheWork(t *testing.T) {
	t.Parallel()
	const url, private = "https://github.com/o/r/pull/1", "what the model said"
	pull := func(ci CI) Work { return Work{State: StateSucceeded, PullRequestURL: url, CI: ci} }
	for name, test := range map[string]struct {
		work      Work
		want, not []string
	}{
		"CI passed":     {pull(CIPassed), []string{url, "CI passed"}, []string{"failed"}},
		"no CI":         {pull(CINone), []string{url, "Nothing ran in CI"}, []string{"passed"}},
		"CI not run":    {pull(CINotRun), []string{"did not run"}, []string{"passed"}},
		"CI unreadable": {pull(CIUnreadable), []string{"may not read"}, []string{"passed"}},
		"CI timed out":  {pull(CITimedOut), []string{"did not finish"}, []string{"passed"}},
		"superseded":    {pull(CISuperseded), []string{"Somebody else"}, []string{"passed"}},
		"CI failed": {Work{State: StateFailed, PullRequestURL: url, CI: CIFailed, FailureCode: "ci_failed", Error: private},
			[]string{url, "`ci_failed`", "close the pull request"}, nil},
		"failed":    {Work{State: StateFailed, FailureCode: "no_changes", Error: private}, []string{"`no_changes`", "label"}, []string{"pull request"}},
		"no answer": {Work{State: StateFailed, FailureCode: "no_answer"}, []string{"`no_answer`", "nobody answered"}, nil},
	} {
		test.work.ID = "w1"
		got := Delivery{Kind: DeliveryResult, Work: test.work}.comment()
		text := got.Lead + "\n" + got.Text
		if !strings.Contains(text, "w1") || strings.Contains(text, private) || got.Quote != "" {
			t.Errorf("%s: %q", name, text)
		}
		for _, want := range test.want {
			if !strings.Contains(text, want) {
				t.Errorf("%s: %q lacks %q", name, text, want)
			}
		}
		for _, not := range test.not {
			if strings.Contains(text, not) {
				t.Errorf("%s: %q has %q", name, text, not)
			}
		}
	}
}

func TestOneCommentThatIsRefusedDoesNotHoldTheNextBack(t *testing.T) {
	t.Parallel()
	refused, other := aboutQuestion(), aboutQuestion()
	other.ID, other.Work.IssueNumber = "other", 9
	store := &fakeStore{issues: []string{"issue"}, deliveries: []Delivery{refused, other}}
	start(t, store, runner{run: succeed, comment: func(c codehost.Comment) (int64, error) {
		if len(store.ended()) > 0 {
			t.Error("written after the run")
		}
		if c.Issue == 7 {
			return 0, errors.New("refused")
		}
		return 3, nil
	}}, Options{})
	waitFor(t, "the run", func() bool { return len(store.ended()) == 1 })
	store.set(func() {
		if fmt.Sprint(store.delivered) != "map[other:3]" {
			t.Errorf("delivered = %v", store.delivered)
		}
	})
}

func TestQuestionsThatCannotBeReadDoNotKeepTheOthersOut(t *testing.T) {
	t.Parallel()
	store := &fakeStore{}
	for i := 1; i <= 5; i++ {
		store.open = append(store.open, OpenQuestion{WorkID: fmt.Sprint("w", i), Issue: i})
	}
	m := &Manager{store: store, ctx: t.Context(), options: Options{Redact: strings.Clone}, runner: runner{
		replies: func(issue int, _ int64) ([]codehost.Reply, error) {
			if issue <= 3 {
				return nil, errors.New("too many comments")
			}
			return nil, nil
		},
	}}
	m.hear()
	if len(store.heard) != 0 {
		t.Fatalf("heard = %q after three failures", store.heard)
	}
	m.hear()
	if !slices.Equal(store.heard, []string{"w4", "w5"}) {
		t.Errorf("heard = %q", store.heard)
	}
}
