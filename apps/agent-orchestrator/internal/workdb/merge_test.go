package workdb

import (
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const prURL = "https://github.com/o/r/pull/9"

func merged(commit string) work.Ending {
	return work.Ending{State: work.StateSucceeded, PullRequestURL: prURL, CI: work.CIPassed, Merged: true, MergedCommit: commit}
}

func watchedOf(t *testing.T, s *Store) []work.Watched {
	t.Helper()
	got, err := s.Watched(ctx)
	must(t, err)
	return got
}

func TestAMergeByTheApplicationIsWatchedUntilItsOutcomeIsKnown(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	publication := work.Publication{Commit: "c1"}
	publication.PullRequest.Title = "the title"
	must(t, s.SavePublication(ctx, "r1", publication))
	must(t, s.Finish(ctx, "r1", merged("m1")))

	watched := watchedOf(t, s)
	if len(watched) != 1 || watched[0].WorkID != "w1" || watched[0].Commit != "m1" || watched[0].PullRequest != 9 || watched[0].Title != "the title" {
		t.Fatalf("watched = %+v", watched)
	}
	if got := get(t, s, "w1"); !got.AutoMerged || got.MergeTime.IsZero() {
		t.Errorf("work = %+v", got)
	}

	must(t, s.SettleWatch(ctx, "w1", work.Verdict{Done: true}))
	if got := watchedOf(t, s); len(got) != 0 {
		t.Errorf("watched = %+v", got)
	}
}

func TestAStopOfMergingHoldsUntilAPersonResumes(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.SavePublication(ctx, "r1", work.Publication{Commit: "c1"}))
	must(t, s.Finish(ctx, "r1", merged("m1")))

	must(t, s.SettleWatch(ctx, "w1", work.Verdict{Done: true, RevertURL: "revert-url", Stop: "why"}))

	if got := get(t, s, "w1"); got.RevertURL != "revert-url" {
		t.Errorf("work = %+v", got)
	}
	status, err := s.Status(ctx)
	must(t, err)
	if status.MergingStopped != "why" || status.Reverted != 1 || status.AutoMerged != 1 || status.Paused {
		t.Errorf("status = %+v", status)
	}
	// Other work goes on, and knows.
	add(t, s, "w2")
	if got := claim(t, s, "r2"); !got.MergingStopped {
		t.Error("the run does not know")
	}
	dueNotices(t, s, work.NoticeMergingStopped)

	must(t, s.Resume(ctx, "me"))
	status, err = s.Status(ctx)
	must(t, err)
	if status.MergingStopped != "" {
		t.Errorf("still stopped: %s", status.MergingStopped)
	}
}

func TestAReasonNotToMergeIsKeptAndTold(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.SavePublication(ctx, "r1", work.Publication{Commit: "c1"}))
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded, PullRequestURL: prURL, CI: work.CIPassed, MergeNote: work.NoteConflict}))

	if got := get(t, s, "w1"); got.MergeNote != work.NoteConflict {
		t.Errorf("work = %+v", got)
	}
	// It came from no issue: it is told on the pull request.
	next(t, s, "w1", work.DeliveryResult, 0)
}

func TestHowOftenAChangeIsMergedWithoutAPersonsHand(t *testing.T) {
	s := newStore(t)
	for _, c := range []struct {
		id     string
		ending work.Ending
	}{
		{"clean", work.Ending{State: work.StateSucceeded, PullRequestURL: prURL, Merged: true}},
		{"edited", work.Ending{State: work.StateSucceeded, PullRequestURL: prURL, Merged: true, Edited: true}},
		{"unmerged", work.Ending{State: work.StateSucceeded, PullRequestURL: prURL}},
		{"later", work.Ending{State: work.StateSucceeded, PullRequestURL: prURL}},
	} {
		add(t, s, c.id)
		claim(t, s, "r-"+c.id)
		must(t, s.SavePublication(ctx, "r-"+c.id, work.Publication{Commit: "c"}))
		must(t, s.Finish(ctx, "r-"+c.id, c.ending))
	}
	// A person added a commit before merging it.
	must(t, s.SettleMerge(ctx, "later", true, "another"))

	status, err := s.Status(ctx)

	must(t, err)
	if status.Merged != 3 || status.MergedUnedited != 1 || status.AutoMerged != 0 {
		t.Errorf("status = %+v", status)
	}
}
