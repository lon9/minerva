package work

import (
	"errors"
	"strings"
	"testing"
)

func TestAWatchedMergeIsSettledOnlyWhenItsOutcomeIsKnown(t *testing.T) {
	store := &fakeStore{watched: []Watched{{WorkID: "waits"}, {WorkID: "done"}, {WorkID: "broke"}, {WorkID: "away"}}}
	m := &Manager{store: store, ctx: t.Context(), options: Options{Redact: func(s string) string { return s }}, runner: runner{
		after: func(merged Watched) (Verdict, error) {
			switch merged.WorkID {
			case "done":
				return Verdict{Done: true}, nil
			case "broke":
				return Verdict{Done: true, RevertURL: "u", Stop: "why"}, nil
			case "away":
				return Verdict{}, errors.New("away")
			}
			return Verdict{}, nil
		},
	}}

	m.watch()

	if len(store.verdicts) != 2 || !store.verdicts["done"].Done || store.verdicts["broke"].RevertURL != "u" {
		t.Errorf("verdicts = %+v", store.verdicts)
	}
}

func TestAPersonIsToldWhyAPullRequestIsNotMerged(t *testing.T) {
	succeeded := Work{ID: "w", State: StateSucceeded, IssueNumber: 3, PullRequestURL: "https://github.com/o/r/pull/9", CI: CIPassed, MergeNote: NoteFindings}
	comment := Delivery{Kind: DeliveryResult, Work: succeeded}.comment()

	if comment.Issue != 3 || !strings.Contains(comment.Lead, "not merged by itself") || !strings.Contains(comment.Lead, "review_findings") {
		t.Errorf("comment = %+v", comment)
	}

	// Work that did not come from an issue is told on its pull request.
	succeeded.IssueNumber = 0
	if got := (Delivery{Kind: DeliveryResult, Work: succeeded}).comment(); got.Issue != 9 {
		t.Errorf("thread = %d", got.Issue)
	}

	succeeded.MergeNote, succeeded.AutoMerged = "", true
	if got := (Delivery{Kind: DeliveryResult, Work: succeeded}).comment(); !strings.Contains(got.Lead, "is merged") {
		t.Errorf("lead = %q", got.Lead)
	}
}

func TestEveryReasonHasWords(t *testing.T) {
	for _, note := range []MergeNote{NoteStopped, NoteNoChecks, NoteNoReview, NoteFindings, NoteCI, NoteChanged, NoteTooLarge,
		NoteChangesRequested, NoteNoRequiredChecks, NoteBypass, NoteBaseNotPassing, NoteConflict, NoteBlocked} {
		if note.sentence() == MergeNote("").sentence() {
			t.Errorf("%s has no words", note)
		}
	}
}

func TestTheNumberOfAPullRequest(t *testing.T) {
	for url, want := range map[string]int{
		"https://github.com/o/r/pull/19": 19, "https://github.com/o/r": 0, "": 0, "https://github.com/o/r/pull/x": 0, "https://github.com/o/r/pull/-1": 0,
	} {
		if got := PullRequestNumber(url); got != want {
			t.Errorf("%q = %d, want %d", url, got, want)
		}
	}
}
