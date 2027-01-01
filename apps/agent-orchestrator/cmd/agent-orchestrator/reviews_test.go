package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// requested has a person request changes of the pull request.
func (o *opened) requested(texts ...string) {
	o.claim.Work.Revisions, o.claim.Kept = nil, ""
	for i, text := range texts {
		o.claim.Work.Revisions = append(o.claim.Work.Revisions, work.Revision{Number: i + 1, Text: text, PullRequest: 1})
	}
}

func TestRequestedChangesAreAddedToThePullRequest(t *testing.T) {
	o := newOpened(t)
	host := hostOf(o.pipeline)
	o.requested("Use a constant")
	journal := &fakeJournal{}

	got, err := o.run(journal, "constant.txt")

	if err != nil || got.LookAgain != ciInterval || got.PullRequestURL != "https://example.invalid/pull/1" {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
	// CI does not matter to it, and one commit is added.
	if len(host.asked) != 0 || len(host.opened) != 1 || len(host.updated) != 1 || len(strings.Fields(o.log("%H"))) != 2 {
		t.Errorf("CI asked %v, opened %d, updated %d, commits %q", host.asked, len(host.opened), len(host.updated), o.log("%H"))
	}
	if p := journal.publication; p == nil || p.Revision != 1 || p.Fixes != 0 || p.Previous != o.claim.Publication.Commit {
		t.Fatalf("publication = %+v", p)
	}

	// Being answered, it is not made again: now it is CI's turn.
	revisions := o.claim.Work.Revisions
	o.next(journal)
	o.claim.Publication.Told, o.claim.Work.Revisions = true, revisions
	host.report, o.model.asked = ciFailed, 0
	journal = &fakeJournal{}
	if _, err := o.run(journal, "fix.txt"); err != nil {
		t.Fatal(err)
	}
	if p := journal.publication; len(host.asked) != 1 || p.Revision != 1 || p.Answered != 1 || p.Fixes != 1 {
		t.Errorf("CI asked %v, publication = %+v", host.asked, p)
	}
}

// The run may end between storing what it publishes and the push.
func TestRequestedChangesThatWereNotPushedAreMadeAgain(t *testing.T) {
	o := newOpened(t)
	o.requested("Use a constant")
	pushed := *o.claim.Publication
	o.claim.Publication = &work.Publication{Commit: strings.Repeat("a", 40), Previous: pushed.Commit, Revision: 1, PullRequest: pushed.PullRequest}
	journal := &fakeJournal{}
	if _, err := o.run(journal, "constant.txt"); err != nil {
		t.Fatal(err)
	}
	if journal.publication == nil || journal.publication.Revision != 1 || journal.publication.Previous != pushed.Commit {
		t.Errorf("publication = %+v", journal.publication)
	}
}

func TestAReviewWithoutAChangeIsNoSuccess(t *testing.T) {
	o := newOpened(t)
	o.requested("Use a constant")
	o.model.replies = append(o.model.replies, finishes)
	got, err := o.run(&fakeJournal{}, "")
	if !errors.Is(err, gitrepo.ErrNoChanges) || got.PullRequestURL == "" || failureCode(err) != "no_changes" {
		t.Errorf("result = %+v, err = %v", got, err)
	}
	if len(hostOf(o.pipeline).updated) != 0 {
		t.Error("the pull request was changed")
	}
}

func TestTheModelIsToldWhatIsRequested(t *testing.T) {
	o := newOpened(t)
	o.requested("Use a constant", "Name it better")
	text := o.assignment(o.claim, gitrepo.Base{}, "c", &correction{requested: true, revision: 2, answered: 1})
	for _, want := range []string{"Request 1 (made already: keep to it):\nUse a constant", "Request 2 (to be made now):\nName it better", "Make all changes that are to be made now"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q lacks %q", text, want)
		}
	}
	if strings.Contains(text, "CI failed") {
		t.Errorf("text = %q", text)
	}
	if text = o.assignment(o.claim, gitrepo.Base{}, "c", &correction{revision: 2, answered: 2, report: ciFailed}); strings.Contains(text, "to be made now") || !strings.Contains(text, "CI failed") {
		t.Errorf("for CI: %q", text)
	}
}

// The run for the first one failed.
func TestARequestThatWasNotMadeIsStillToBeMade(t *testing.T) {
	o := newOpened(t)
	o.requested("Use a constant", "You did not do it")
	_, fix, done, err := o.earlier(context.Background(), hostOf(o.pipeline).remote, o.claim, &fakeJournal{})
	if err != nil || done || fix == nil {
		t.Fatalf("fix = %+v, done = %v, err = %v", fix, done, err)
	}
	if text := o.assignment(o.claim, gitrepo.Base{}, "c", fix); strings.Contains(text, "made already") || strings.Count(text, "(to be made now)") != 2 {
		t.Errorf("text = %q", text)
	}
}

// The run for the first one failed, and the one that was to make both did not push.
func TestRequestsOfAnUnpushedCorrectionAreAllStillToBeMade(t *testing.T) {
	o := newOpened(t)
	o.requested("A", "B")
	first := &fakeJournal{confirm: func(step int) error {
		if step == 1 {
			return errCrash
		}
		return nil
	}}
	if _, err := o.run(first, "x.txt"); !errors.Is(err, errCrash) || first.publication == nil || first.publication.Revision != 2 {
		t.Fatalf("publication = %+v, err = %v", first.publication, err)
	}
	o.next(first)
	o.requested("A", "B", "C")

	_, fix, done, err := o.earlier(context.Background(), hostOf(o.pipeline).remote, o.claim, &fakeJournal{})

	if err != nil || done || fix == nil || fix.answered != 0 {
		t.Fatalf("fix = %+v, done = %v, err = %v", fix, done, err)
	}
	if text := o.assignment(o.claim, gitrepo.Base{}, "c", fix); strings.Contains(text, "made already") || strings.Count(text, "(to be made now)") != 3 {
		t.Errorf("text = %q", text)
	}
}

func TestARevisionHasLimitsOfItsOwn(t *testing.T) {
	o := newOpened(t)
	claim := o.claim
	claim.Work.Steps, claim.Work.Tokens = 3, 100
	if _, err := o.limitsFor(claim); !errors.Is(err, agent.ErrStepLimit) {
		t.Errorf("err = %v", err)
	}
	claim.StepsBefore, claim.TokensBefore = 2, 90
	if got, err := o.limitsFor(claim); err != nil || got.Steps != 2 || got.Tokens != 90 {
		t.Errorf("limits = %+v, err = %v", got, err)
	}
}

func TestReviewsAreAskedForByBranch(t *testing.T) {
	o := newOpened(t)
	got, err := o.Reviews(context.Background(), o.claim.Work, []int64{5})
	if host := hostOf(o.pipeline); err != nil || !got.Open || host.reviewed[0] != "agent/run1 without [5]" {
		t.Errorf("reviews = %+v, asked %v, err = %v", got, host.reviewed, err)
	}
}
