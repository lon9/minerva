package workdb

import (
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

const pullURL = "https://example.invalid/pull/1"

// publish has the run in progress push the commit and wait for its CI.
func publish(t *testing.T, s *Store, runID, commit string) {
	t.Helper()
	must(t, s.SavePublication(ctx, runID, work.Publication{Commit: commit, PullRequest: codehost.PullRequest{Title: "Fix"}}))
	must(t, s.Finish(ctx, runID, work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForCI, Delay: time.Hour, PullRequestURL: pullURL}))
}

func due(t *testing.T, s *Store) {
	t.Helper()
	s.sql(t, `UPDATE works SET not_before = now() - interval '1 second' WHERE waiting_for = 'ci'`)
}

func TestWorkThatWaitsForCIIsLookedAtWhenItIsDue(t *testing.T) {
	url := newDatabase(t)
	first := openStore(t, url)
	must(t, first.Migrate(ctx))
	add(t, first, "w1")
	claim(t, first, "r1")
	publish(t, first, "r1", "c1")

	nothingToClaim(t, first)
	got := get(t, first, "w1")
	if got.State != work.StateWaiting || got.WaitingFor != work.WaitingForCI || got.PullRequestURL != pullURL ||
		got.Attempts != 0 || got.FailureCode != "" || time.Until(got.NotBefore) < 50*time.Minute {
		t.Fatalf("work = %+v", got)
	}
	due(t, first)
	first.Close()

	// After a restart, and once for each time it is due.
	s := openStore(t, url)
	looked := claim(t, s, "r2")
	if looked.Kept != "c1" || looked.Publication == nil || looked.Publication.Commit != "c1" || looked.Published < 0 || looked.Published > time.Minute {
		t.Errorf("claim = %+v", looked)
	}
	nothingToClaim(t, s)
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForCI, Delay: time.Hour, PullRequestURL: pullURL}))
	nothingToClaim(t, s)
}

// Waiting for CI is no outage and no crash, however often it is looked at.
func TestLookingAtCIOftenDoesNotFailTheWork(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r")
	publish(t, s, "r", "c1")
	for i := range maxOutages + 2 {
		due(t, s)
		run := "r" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		claim(t, s, run)
		must(t, s.Finish(ctx, run, work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForCI, PullRequestURL: pullURL}))
	}
	if got := get(t, s, "w1"); got.State != work.StateWaiting || got.Attempts != 0 {
		t.Errorf("work = %+v", got)
	}
}

func TestHowWorkEndsAfterCI(t *testing.T) {
	for name, c := range map[string]struct {
		ending work.Ending
		want   work.State
	}{
		"passed": {work.Ending{State: work.StateSucceeded, CI: work.CIPassed, PullRequestURL: pullURL}, work.StateSucceeded},
		// The pull request is there whatever comes after it.
		"failed":   {work.Ending{State: work.StateFailed, CI: work.CIFailed, FailureCode: "ci_failed"}, work.StateFailed},
		"canceled": {work.Ending{State: work.StateCanceled}, work.StateCanceled},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			add(t, s, "w1")
			claim(t, s, "r1")
			publish(t, s, "r1", "c1")
			due(t, s)
			claim(t, s, "r2")
			must(t, s.Finish(ctx, "r2", c.ending))
			if got := get(t, s, "w1"); got.State != c.want || got.CI != c.ending.CI || got.PullRequestURL != pullURL {
				t.Errorf("work = %+v", got)
			}
		})
	}
}

func TestWorkThatWaitsForCICanBeCanceled(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	publish(t, s, "r1", "c1")

	got, err := s.Cancel(ctx, "w1", "me")
	must(t, err)
	if got.State != work.StateCanceled || got.PullRequestURL != pullURL {
		t.Errorf("work = %+v", got)
	}
	due(t, s)
	nothingToClaim(t, s)
}

// Stopping new work leaves nothing half done.
func TestCIIsLookedAtWhileNewWorkIsStopped(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	publish(t, s, "r1", "c1")
	due(t, s)
	must(t, s.Pause(ctx, "test", "me"))
	claim(t, s, "r2")
}

func TestTheAverageTimeLeavesOutTheWaiting(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))
	s.sql(t, `UPDATE works SET start_time = now() - interval '6 hours'`)
	s.sql(t, `UPDATE runs SET start_time = end_time - interval '60 seconds'`)
	status, err := s.Status(ctx)
	must(t, err)
	if status.AverageSeconds != 60 {
		t.Errorf("average = %d", status.AverageSeconds)
	}
}

// Whatever ends the run after the push, the next one begins with what was pushed.
func TestWhatIsPublishedIsKeptAtOnce(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	ask(t, s, "r1", "A or B?", "old")
	_, err := s.Answer(ctx, "w1", 1, "A", "me")
	must(t, err)
	claim(t, s, "r2")
	must(t, s.SavePublication(ctx, "r2", work.Publication{Commit: "c1"}))
	crash(t, s)

	got := claim(t, s, "r3")
	if got.Kept != "c1" || got.Progress != "" || got.Publication.Told {
		t.Errorf("claim = %+v", got)
	}
	// The clock of CI starts when the work begins to wait, and only then.
	s.sql(t, `UPDATE works SET published_time = NULL, outages = 7`)
	wait := work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForCI, PullRequestURL: pullURL}
	must(t, s.Finish(ctx, "r3", wait))
	s.sql(t, `UPDATE works SET published_time = published_time - interval '1 hour'`)
	if got := claim(t, s, "r4"); !got.Publication.Told || got.Published < time.Hour || got.Published > time.Hour+time.Minute {
		t.Errorf("claim = %+v", got)
	}
	must(t, s.Finish(ctx, "r4", wait))
	if got := claim(t, s, "r5"); got.Published < time.Hour {
		t.Errorf("the clock was set back: %s", got.Published)
	}
}
