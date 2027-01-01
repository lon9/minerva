package work

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

func TestRequestedChangesAreOneRevision(t *testing.T) {
	t.Parallel()
	store := &fakeStore{reviewed: []Reviewed{{Work: Work{ID: "w1"}, Seen: []int64{5}}}}
	m := scheduler(t, store, runner{reviews: func(w Work, seen []int64) (codehost.Reviews, error) {
		if w.ID != "w1" || !slices.Equal(seen, []int64{5}) {
			t.Errorf("asked for %s without %d", w.ID, seen)
		}
		return codehost.Reviews{PullRequest: 7, Open: true, Requests: []codehost.ChangeRequest{
			{ID: 6, By: "octo", Text: "A, secret"}, {ID: 8, By: "cat", Text: "B"}, {ID: 9, By: "octo", Text: "C"}}}, nil
	}})

	m.review()

	if len(store.revised) != 1 || !slices.Equal(store.reviewIDs[0], []int64{6, 8, 9}) {
		t.Fatalf("revised = %+v, %v", store.revised, store.reviewIDs)
	}
	got := store.revised[0]
	if got.Text != "Review by octo:\n\nA, [redacted]\n\nReview by cat:\n\nB\n\nReview by octo:\n\nC" || got.RequestedBy != "github:octo, github:cat" || got.PullRequest != 7 {
		t.Errorf("revision = %+v", got)
	}
}

func TestPullRequestsThatWantNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		reviews codehost.Reviews
		settled string
	}{
		"no review": {codehost.Reviews{PullRequest: 7, Open: true}, ""},
		"merged":    {codehost.Reviews{PullRequest: 7, Merged: true}, "true"},
		"closed":    {codehost.Reviews{PullRequest: 7}, "false"},
	} {
		t.Run(name, func(t *testing.T) {
			store := &fakeStore{reviewed: []Reviewed{{Work: Work{ID: "w1"}}}}
			scheduler(t, store, runner{reviews: func(Work, []int64) (codehost.Reviews, error) { return c.reviews, nil }}).review()
			settled := ""
			if merged, ok := store.settled["w1"]; ok {
				settled = map[bool]string{true: "true", false: "false"}[merged]
			}
			if len(store.revised) != 0 || settled != c.settled {
				t.Errorf("revised = %+v, settled = %v", store.revised, store.settled)
			}
		})
	}
}

func TestReviewsThatCannotBeReadEndTheRound(t *testing.T) {
	t.Parallel()
	store, asked := &fakeStore{}, 0
	for _, id := range []string{"1", "2", "3", "4", "5"} {
		store.reviewed = append(store.reviewed, Reviewed{Work: Work{ID: id}})
	}
	r := runner{reviews: func(w Work, _ []int64) (codehost.Reviews, error) {
		asked++
		if w.ID == "2" {
			return codehost.Reviews{PullRequest: 1, Open: true, Requests: []codehost.ChangeRequest{{ID: 1}}}, nil
		}
		return codehost.Reviews{}, errors.New("x")
	}}
	scheduler(t, store, r).review()
	if asked != 4 || len(store.revised) != 1 {
		t.Errorf("asked %d times, revised = %+v", asked, store.revised)
	}
}

func TestARequestHasALimit(t *testing.T) {
	t.Parallel()
	long := codehost.ChangeRequest{ID: 1, By: "octo", Text: strings.Repeat("あ", maxRevisionBytes)}
	short := codehost.ChangeRequest{ID: 2, By: "cat", Text: "B"}

	// What does not fit is not taken for seen.
	text, by, ids := requestOf([]codehost.ChangeRequest{long, short}, strings.Clone)
	if len(text) > maxRevisionBytes || !strings.HasSuffix(text, "あ"+cutNote) || by != "github:octo" || !slices.Equal(ids, []int64{1}) {
		t.Errorf("%d bytes, by %s, ids = %v", len(text), by, ids)
	}
	text, by, ids = requestOf([]codehost.ChangeRequest{short, long}, strings.Clone)
	if text != "Review by cat:\n\nB" || by != "github:cat" || !slices.Equal(ids, []int64{2}) {
		t.Errorf("%q, by %s, ids = %v", text, by, ids)
	}
}

func TestWhatIsToldAfterARevision(t *testing.T) {
	t.Parallel()
	revisions := []Revision{{Number: 1, PullRequest: 7}, {Number: 2, PullRequest: 8}}
	for name, c := range map[string]struct {
		kind   DeliveryKind
		number int
		work   Work
		thread int
		want   string
	}{
		"first result": {DeliveryResult, 0, Work{State: StateSucceeded, CI: CIPassed}, 3, "The change is in a pull request"},
		"done":         {DeliveryResult, 2, Work{State: StateSucceeded, CI: CIPassed}, 8, "please review again.\n\nCI passed."},
		"failed":       {DeliveryResult, 2, Work{State: StateFailed, FailureCode: "no_changes", Error: "private"}, 8, "the agent changed nothing (`no_changes`)"},
		"superseded":   {DeliveryResult, 1, Work{State: StateSucceeded, CI: CISuperseded}, 7, "Somebody else"},
		"too many":     {DeliveryLimit, 2, Work{State: StateSucceeded}, 8, "5 times"},
		"a question":   {DeliveryQuestion, 1, Work{State: StateWaiting}, 8, "needs an answer"},
	} {
		c.work.IssueNumber, c.work.Revisions = 3, revisions
		got := Delivery{Kind: c.kind, Number: c.number, Work: c.work}.comment()
		if got.Issue != c.thread || !strings.Contains(got.Lead, c.want) || strings.Contains(got.Lead+got.Text, "private") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
