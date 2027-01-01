package workdb

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// triaging returns a Store of a repository that asks for tasks to be triaged.
func triaging(t *testing.T) *Store {
	t.Helper()
	s := newStore(t)
	must(t, s.SetTriage(ctx, true))
	return s
}

// finishTriage runs the triage of the next work, which has to be id.
func finishTriage(t *testing.T, s *Store, id string, result work.TriageResult) work.Claim {
	t.Helper()
	c := claim(t, s, "triage of "+id)
	if c.Work.ID != id || c.Triage == nil {
		t.Fatalf("claimed %s, triage %v, want the triage of %s", c.Work.ID, c.Triage != nil, id)
	}
	result.Done = true
	must(t, s.Finish(ctx, "triage of "+id, work.Ending{State: work.StateQueued, Triage: &result}))
	return c
}

func parts(titles ...string) []work.NewPart {
	var out []work.NewPart
	for _, title := range titles {
		out = append(out, work.NewPart{Title: title, Issue: title + "\nand more"})
	}
	return out
}

// split submits work and splits it into parts, the second after the first.
func split(t *testing.T, s *Store) (ids []string) {
	t.Helper()
	submit(t, s, "big", "")
	two := parts("store", "api")
	two[1].DependsOn = []int{1}
	finishTriage(t, s, "big", work.TriageResult{Priority: work.PriorityHigh, Parts: two})
	for _, part := range get(t, s, "big").Parts {
		ids = append(ids, part.ID)
	}
	if len(ids) != 2 {
		t.Fatalf("parts: %v", ids)
	}
	return ids
}

func endsMerged(url string) work.Ending {
	return work.Ending{State: work.StateSucceeded, PullRequestURL: url, Merged: true, CI: work.CIPassed}
}

func TestATriageSaysWhereTheWorkBelongs(t *testing.T) {
	s := triaging(t)
	submit(t, s, "other", work.PriorityLow)
	finishTriage(t, s, "other", work.TriageResult{})
	submit(t, s, "plain", "")
	finishTriage(t, s, "plain", work.TriageResult{Priority: work.PriorityMedium})
	submit(t, s, "urgent", "")

	// What is not triaged yet comes first: only then is it known where it belongs.
	finishTriage(t, s, "urgent", work.TriageResult{Priority: work.PriorityHigh, Reason: "Users lose data."})

	w := get(t, s, "urgent")
	if w.State != work.StateQueued || !w.StartTime.IsZero() || w.Attempts != 0 || w.ModelPriority != work.PriorityHigh || w.PriorityReason != "Users lose data." {
		t.Errorf("urgent = %+v", w)
	}
	if got := order(t, s, 3); !slices.Equal(got, []string{"urgent", "plain", "other"}) {
		t.Errorf("order %v", got)
	}
}

func TestATriageCountsNeitherAsABeginningNorAgainstTheWork(t *testing.T) {
	s := triaging(t)
	submit(t, s, "a", "")
	claim(t, s, "r")
	must(t, s.AddUsage(ctx, "r", 3, 500))
	must(t, s.Finish(ctx, "r", work.Ending{State: work.StateQueued, Triage: &work.TriageResult{Done: true}}))

	c := claim(t, s, "r2")

	status, err := s.Status(ctx)
	must(t, err)
	if c.Triage != nil || c.StepsBefore != 3 || c.TokensBefore != 500 || status.TodayStarted != 1 || status.TodayTokens != 500 {
		t.Errorf("claim %+v, started %d, tokens %d", c, status.TodayStarted, status.TodayTokens)
	}
}

func TestATriageThatDidNotEndIsMadeAgain(t *testing.T) {
	for name, ending := range map[string]work.Ending{
		"stopped":   {State: work.StateQueued, Triage: &work.TriageResult{}},
		"an outage": {State: work.StateWaiting, WaitFor: work.WaitingForService, Triage: &work.TriageResult{}},
	} {
		t.Run(name, func(t *testing.T) {
			s := triaging(t)
			submit(t, s, "a", "")
			claim(t, s, "r")
			must(t, s.Finish(ctx, "r", ending))

			if c := claim(t, s, "r2"); c.Triage == nil {
				t.Errorf("not triaged again: %+v", c.Work)
			}
		})
	}
}

func TestOnlyWhatAPersonAskedForAndNothingWithoutTheSettingIsTriaged(t *testing.T) {
	s := newStore(t)
	submit(t, s, "a", "")
	if c := claim(t, s, "r"); c.Triage != nil || c.Split != nil {
		t.Errorf("triaged without the setting: %+v", c)
	}
	must(t, s.Finish(ctx, "r", work.Ending{State: work.StateQueued}))
	must(t, s.SetTriage(ctx, true))
	s.sql(t, `UPDATE works SET base_commit = 'abc'`)

	if c := claim(t, s, "r2"); c.Triage != nil {
		t.Error("work that was begun is triaged")
	}
}

func TestATriageIsToldOfTheOtherOpenWorkButNotWhatWaitsForIt(t *testing.T) {
	s := triaging(t)
	_, err := s.Add(ctx, "open", work.Submission{Issue: "The first line\nThe second"})
	must(t, err)
	finishTriage(t, s, "open", work.TriageResult{})
	submit(t, s, "done", "")
	finishTriage(t, s, "done", work.TriageResult{Priority: work.PriorityHigh})
	complete(t, s, "done", endsMerged("u"))
	submit(t, s, "a", work.PriorityHigh)
	submit(t, s, "behind", "", "a")

	c := claim(t, s, "r")

	var ids []string
	for _, candidate := range c.Triage.Open {
		ids = append(ids, candidate.ID+": "+candidate.Title)
	}
	if c.Work.ID != "a" || !slices.Equal(ids, []string{"open: The first line"}) {
		t.Errorf("triage of %s is told of %v", c.Work.ID, ids)
	}
}

func TestAGuessedDependencyIsWaitedForButTakesNothingAway(t *testing.T) {
	s := triaging(t)
	submit(t, s, "first", "")
	finishTriage(t, s, "first", work.TriageResult{Priority: work.PriorityLow})
	submit(t, s, "second", "")
	finishTriage(t, s, "second", work.TriageResult{DependsOn: []string{"first", "nothing"}})

	w := get(t, s, "second")
	if !isBlocked(w) || len(w.DependsOn) != 1 || !w.DependsOn[0].Guessed {
		t.Fatalf("second = %+v", w)
	}
	// It is closed without a merge: the guess is given up, and the person's task is not.
	_, err := s.Cancel(ctx, "first", "")
	must(t, err)
	must(t, s.SettleMerge(ctx, "first", false, ""))

	if w = get(t, s, "second"); w.State != work.StateQueued || len(w.DependsOn) != 0 {
		t.Errorf("second = %+v", w)
	}
}

func TestAGuessThatWouldMakeACycleIsLeftOut(t *testing.T) {
	s := triaging(t)
	submit(t, s, "a", work.PriorityHigh)
	submit(t, s, "b", "", "a")

	finishTriage(t, s, "a", work.TriageResult{DependsOn: []string{"b"}})

	if w := get(t, s, "a"); w.State != work.StateQueued || len(w.DependsOn) != 0 {
		t.Errorf("a = %+v", w)
	}
}

func TestASplitTaskWaitsForItsPartsWhichKeepItsOrderAndItsDependencies(t *testing.T) {
	s := triaging(t)
	submit(t, s, "before", work.PriorityHigh)
	finishTriage(t, s, "before", work.TriageResult{})
	complete(t, s, "before", work.Ending{State: work.StateSucceeded, PullRequestURL: "u"})
	submit(t, s, "big", work.PriorityHigh, "before")
	must(t, s.SettleMerge(ctx, "before", true, ""))
	two := parts("store", "api")
	two[1].DependsOn = []int{1}
	finishTriage(t, s, "big", work.TriageResult{Parts: two})

	big := get(t, s, "big")
	if big.State != work.StateWaiting || big.WaitingFor != work.WaitingForChildren || len(big.Parts) != 2 {
		t.Fatalf("big = %+v", big)
	}
	first, second := get(t, s, big.Parts[0].ID), get(t, s, big.Parts[1].ID)
	if first.State != work.StateQueued || first.Parent != "big" || first.Priority != work.PriorityHigh ||
		!strings.HasPrefix(first.Issue, "store") || !isBlocked(second) || second.DependsOn[0].ID != first.ID || second.DependsOn[0].Guessed {
		t.Errorf("parts: %+v and %+v", first, second)
	}
	if c := claim(t, s, "r"); c.Work.ID != first.ID || c.Triage != nil {
		t.Errorf("claimed %s, triage %v", c.Work.ID, c.Triage)
	}
}

func TestThePartsAreNotSplitAgainWhileTooManyAreOpenOrNothingMayBeMerged(t *testing.T) {
	s := triaging(t)
	s.sql(t, `UPDATE control SET merging_stopped = 'CI failed'`)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b")})

	if w := get(t, s, "big"); w.State != work.StateQueued || w.Parts != nil {
		t.Errorf("split although nothing is merged: %+v", w)
	}
}

func TestWhenEveryPartIsMergedTheTaskIsCheckedAndDone(t *testing.T) {
	s := triaging(t)
	ids := split(t, s)
	submit(t, s, "after", "", "big")
	complete(t, s, ids[0], endsMerged("u1"))
	complete(t, s, ids[1], endsMerged("u2"))

	c := claim(t, s, "check")
	if c.Work.ID != "big" || c.Triage != nil || c.Split == nil || len(c.Split.Parts) != 2 ||
		c.Split.Parts[0] != (work.PartState{Title: "store", Outcome: work.PartMerged, PullRequestURL: "u1"}) {
		t.Fatalf("claim of %s: %+v", c.Work.ID, c.Split)
	}
	must(t, s.Finish(ctx, "check", work.Ending{State: work.StateSucceeded, Merged: true, Split: &work.SplitResult{}}))

	if w := get(t, s, "big"); w.State != work.StateSucceeded || w.MergeTime.IsZero() {
		t.Errorf("big = %+v", w)
	}
	if w := get(t, s, "after"); w.State != work.StateQueued {
		t.Errorf("what depends on the task is %s", w.State)
	}
	status, err := s.Status(ctx)
	must(t, err)
	// The task itself has no pull request.
	if status.Merged != 2 || status.Splits[work.StateSucceeded] != 1 || status.Replans != 0 {
		t.Errorf("status %+v", status)
	}
}

func TestPartsAreAddedOnce(t *testing.T) {
	s := triaging(t)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b")})
	more := work.Ending{State: work.StateWaiting, WaitFor: work.WaitingForChildren, Split: &work.SplitResult{Parts: parts("rest")}}
	runs := 0
	merge := func(count int) {
		for range count {
			c := claim(t, s, "r"+fmt.Sprint(runs))
			must(t, s.Finish(ctx, "r"+fmt.Sprint(runs), endsMerged("u"+c.Work.ID)))
			runs++
		}
	}
	merge(2)

	complete(t, s, "big", more)
	if w := get(t, s, "big"); w.WaitingFor != work.WaitingForChildren || len(w.Parts) != 3 || w.Attempts != 0 {
		t.Fatalf("big = %+v", w)
	}
	merge(1)
	claim(t, s, "second check")
	must(t, s.Finish(ctx, "second check", more))

	if w := get(t, s, "big"); w.State != work.StateFailed || w.FailureCode != work.FailurePartsLeft || len(w.Parts) != 3 {
		t.Errorf("big = %+v", w)
	}
	status, err := s.Status(ctx)
	must(t, err)
	notices, err := s.DueNotices(ctx)
	must(t, err)
	if status.Replans != 1 || status.Splits[work.StateFailed] != 1 || len(notices) != 1 || notices[0].Kind != work.NoticeSplitFailed {
		t.Errorf("status %+v, notices %+v", status, notices)
	}
}

func TestAPartThatFailsIsLookedAtWhenTheOthersAreSettled(t *testing.T) {
	s := triaging(t)
	ids := split(t, s)

	complete(t, s, ids[0], work.Ending{State: work.StateFailed, FailureCode: "no_changes"})
	// The dependencies are settled by the look at the pull requests.
	for _, w := range unmerged(t, s) {
		must(t, s.SettleMerge(ctx, w, false, ""))
	}

	c := claim(t, s, "check")
	if c.Work.ID != "big" || c.Split.Parts[0].Outcome != work.PartFailed || c.Split.Parts[1].Outcome != work.PartFailed {
		t.Errorf("claim of %s: %+v", c.Work.ID, c.Split)
	}
}

// The task is given up with it: what is left of it is not made and merged for nothing.
func TestClosingThePullRequestOfAPartStopsTheTask(t *testing.T) {
	s := triaging(t)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b")})
	first, second := get(t, s, "big").Parts[0].ID, get(t, s, "big").Parts[1].ID
	complete(t, s, first, work.Ending{State: work.StateSucceeded, PullRequestURL: "u1"})
	// Its pull request is open: the parent waits, and it is looked at.
	if w := get(t, s, "big"); w.WaitingFor != work.WaitingForChildren || !slices.Equal(unmerged(t, s), []string{first}) {
		t.Fatalf("big = %+v, unmerged %v", w, unmerged(t, s))
	}

	must(t, s.SettleMerge(ctx, first, false, ""))

	if w := get(t, s, "big"); w.State != work.StateFailed || w.FailureCode != work.FailurePartClosed {
		t.Errorf("big = %+v", w)
	}
	nothingIsLeft(t, s, second)
}

func nothingIsLeft(t *testing.T, s *Store, part string) {
	t.Helper()
	if w := get(t, s, part); w.State != work.StateCanceled {
		t.Errorf("the next part is %s", w.State)
	}
	if c, found, err := s.Claim(ctx, "after", lease); err != nil || found {
		t.Errorf("claimed %s, err %v", c.Work.ID, err)
	}
}
func TestCancelingASplitTaskEndsItsParts(t *testing.T) {
	s := triaging(t)
	ids := split(t, s)
	claim(t, s, "r")

	_, err := s.Cancel(ctx, "big", "")
	must(t, err)

	if err := s.Renew(ctx, "r", time.Minute); err != work.ErrCanceled {
		t.Errorf("the running part is told %v", err)
	}
	if w := get(t, s, ids[1]); w.State != work.StateCanceled {
		t.Errorf("the waiting part is %s", w.State)
	}
}

func TestASplitTaskIsKeptWhileAnyOfItIsOpen(t *testing.T) {
	s := triaging(t)
	ids := split(t, s)
	complete(t, s, ids[0], endsMerged("u1"))
	s.sql(t, `UPDATE works SET end_time = now() - interval '100 days' WHERE end_time IS NOT NULL`)

	must(t, s.Prune(ctx, time.Hour))

	if w := get(t, s, ids[0]); w.ID == "" {
		t.Error("a part of an open task was deleted")
	}
}

func TestANewMarkOnAnIssueThatWasOnlyTriagedBeginsItAgain(t *testing.T) {
	s := triaging(t)
	_, err := s.Add(ctx, "a", work.Submission{Issue: "x", IssueNumber: 7, IssueMark: "m1"})
	must(t, err)
	finishTriage(t, s, "a", work.TriageResult{})

	// Only triaged: a new mark on its issue begins it again.
	_, err = s.NewIssues(ctx, []codehost.Issue{{Number: 7, Mark: "m2"}})
	must(t, err)
	var used int
	must(t, s.pool.QueryRow(ctx, `SELECT count(*) FROM marks WHERE mark = 'm2'`).Scan(&used))
	if used != 0 {
		t.Error("the new mark is used up")
	}
}

// Else the parent would no longer be counted as split, but as merged by a pull request of its own.
func TestThePartsAreKeptAsLongAsTheTaskTheyAreOf(t *testing.T) {
	s := triaging(t)
	ids := split(t, s)
	complete(t, s, ids[0], endsMerged("u1"))
	complete(t, s, ids[1], endsMerged("u2"))
	complete(t, s, "big", work.Ending{State: work.StateSucceeded, Merged: true})
	s.sql(t, `UPDATE works SET end_time = now() - interval '100 days' WHERE parent <> ''`)

	must(t, s.Prune(ctx, 90*24*time.Hour))

	status, err := s.Status(ctx)
	must(t, err)
	if status.Merged != 2 || status.Splits[work.StateSucceeded] != 1 {
		t.Errorf("status %+v", status)
	}
	s.sql(t, `UPDATE works SET end_time = now() - interval '100 days'`)
	// The parts go in the pass after that of their task.
	must(t, s.Prune(ctx, 90*24*time.Hour))
	must(t, s.Prune(ctx, 90*24*time.Hour))
	if left, err := s.List(ctx); err != nil || len(left) != 0 {
		t.Errorf("left %v, err %v", left, err)
	}
}

func TestAGuessIsNotWaitedForWithoutEnd(t *testing.T) {
	s := triaging(t)
	submit(t, s, "first", "")
	finishTriage(t, s, "first", work.TriageResult{})
	complete(t, s, "first", work.Ending{State: work.StateSucceeded, PullRequestURL: "u"})
	s.sql(t, `UPDATE works SET review_until = now() + interval '1 day' WHERE id = 'first'`)
	submit(t, s, "guessed", "")
	finishTriage(t, s, "guessed", work.TriageResult{DependsOn: []string{"first"}})
	submit(t, s, "named", "", "first")
	s.sql(t, `UPDATE works SET queued_time = now() - interval '8 days' WHERE id IN ('guessed', 'named')`)

	must(t, s.Fire(ctx))

	if w := get(t, s, "guessed"); w.State != work.StateQueued || len(w.DependsOn) != 0 {
		t.Errorf("a guess is still waited for: %+v", w)
	}
	// What a person said is waited for as before.
	if w := get(t, s, "named"); !isBlocked(w) {
		t.Errorf("named = %+v", w)
	}
}

func TestAPersonIsToldOfATaskThatWaitsForThePullRequestsOfItsParts(t *testing.T) {
	s := triaging(t)
	ids := split(t, s)
	complete(t, s, ids[0], work.Ending{State: work.StateFailed, FailureCode: "token_limit", PullRequestURL: "u1"})
	must(t, s.SettleMerge(ctx, ids[0], true, ""))
	complete(t, s, ids[1], work.Ending{State: work.StateSucceeded, PullRequestURL: "u2"})
	if notices, err := s.DueNotices(ctx); err != nil || len(notices) != 0 {
		t.Fatalf("told at once: %+v, %v", notices, err)
	}
	s.sql(t, `UPDATE works SET end_time = now() - interval '7 hours' WHERE parent = 'big'`)

	notices, err := s.DueNotices(ctx)

	must(t, err)
	if len(notices) != 1 || notices[0].Kind != work.NoticeSplitWaiting || notices[0].WorkID != "big" {
		t.Errorf("notices = %+v", notices)
	}
}

func TestOnlyAWorkThatWasBegunUsesUpTheNewMarkOfItsIssue(t *testing.T) {
	for name, tc := range map[string]struct {
		change string
		used   bool
	}{
		"triage cut off": {change: `UPDATE works SET tokens = 5`},
		"begun":          {change: `UPDATE works SET tokens = 5, base_commit = 'abc'`, used: true},
		"being revised":  {change: `UPDATE works SET tokens = 5, tokens_before = 5, base_commit = 'abc', publication = '{}'`, used: true},
	} {
		s := triaging(t)
		_, err := s.Add(ctx, "a", work.Submission{Issue: "x", IssueNumber: 7, IssueMark: "m1"})
		must(t, err)
		s.sql(t, tc.change)

		_, err = s.NewIssues(ctx, []codehost.Issue{{Number: 7, Mark: "m2"}})

		must(t, err)
		var used bool
		must(t, s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM marks WHERE mark = 'm2')`).Scan(&used))
		if used != tc.used {
			t.Errorf("%s: the new mark is used up: %v", name, used)
		}
	}
}

func TestPartsDoNotTakeTheQueueFromPeopleAndAreBounded(t *testing.T) {
	s := triaging(t)
	for i := range 5 {
		id := fmt.Sprint("big", i)
		submit(t, s, id, work.PriorityHigh)
		finishTriage(t, s, id, work.TriageResult{Parts: parts("a", "b", "c", "d", "e")})
	}
	var open int
	must(t, s.pool.QueryRow(ctx, `SELECT count(*) FROM works WHERE parent <> ''`).Scan(&open))
	if open != MaxQueued {
		t.Errorf("%d parts", open)
	}
	// The fifth was not split and waits as itself.
	for i := range MaxQueued - 1 {
		submit(t, s, fmt.Sprint("more", i), "")
	}
}

func TestCancelingAPartStopsTheTask(t *testing.T) {
	s := triaging(t)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b")})
	big := get(t, s, "big")

	_, err := s.Cancel(ctx, big.Parts[0].ID, "")

	must(t, err)
	if w := get(t, s, "big"); w.State != work.StateFailed || w.FailureCode != work.FailurePartClosed {
		t.Errorf("big = %+v", w)
	}
	nothingIsLeft(t, s, big.Parts[1].ID)
}

// A part that is being made while an earlier one is given up is stopped too.
func TestARunningPartIsStoppedWhenThePullRequestOfAnEarlierOneIsClosed(t *testing.T) {
	s := triaging(t)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b")})
	first, second := get(t, s, "big").Parts[0].ID, get(t, s, "big").Parts[1].ID
	complete(t, s, first, work.Ending{State: work.StateSucceeded, PullRequestURL: "u1"})
	s.sql(t, `DELETE FROM dependencies WHERE work_id = $1`, second)
	s.sql(t, `UPDATE works SET state = 'queued', waiting_for = '' WHERE id = $1`, second)
	claim(t, s, "r")

	must(t, s.SettleMerge(ctx, first, false, ""))

	if err := s.Renew(ctx, "r", time.Minute); err != work.ErrCanceled {
		t.Errorf("the running part is told %v", err)
	}
}

func TestATriageThatDidNotEndCountsAgainstTheWorkUntilOneDoes(t *testing.T) {
	s := triaging(t)
	submit(t, s, "a", "")
	claim(t, s, "r")
	must(t, s.AddUsage(ctx, "r", 1, 100))
	must(t, s.Finish(ctx, "r", work.Ending{State: work.StateQueued, Triage: &work.TriageResult{}}))

	if c := claim(t, s, "r2"); c.TokensBefore != 0 || c.Work.Tokens != 100 {
		t.Errorf("claim: %d of %d do not count", c.TokensBefore, c.Work.Tokens)
	}
}

// Parts that nothing else orders would be made side by side from the same commit, and conflict.
func TestThePartsAreDoneOneAfterAnother(t *testing.T) {
	s := triaging(t)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b", "c")})
	big := get(t, s, "big")
	first, second, third := big.Parts[0].ID, big.Parts[1].ID, big.Parts[2].ID
	if w := get(t, s, second); !isBlocked(w) || w.DependsOn[0].ID != first || !w.DependsOn[0].Guessed || !isBlocked(get(t, s, third)) {
		t.Fatalf("second = %+v", w)
	}
	complete(t, s, first, endsMerged("u1"))

	if w := get(t, s, second); w.State != work.StateQueued {
		t.Errorf("after the first is merged the second is %+v", w)
	}
	// One that comes to nothing does not take the next one with it.
	complete(t, s, second, work.Ending{State: work.StateFailed, FailureCode: "no_changes"})
	for _, id := range unmerged(t, s) {
		must(t, s.SettleMerge(ctx, id, false, ""))
	}
	if w := get(t, s, third); w.State != work.StateQueued {
		t.Errorf("third = %+v", w)
	}
}

func TestAPersonIsToldWhileTheNextPartWaitsForAPullRequest(t *testing.T) {
	s := triaging(t)
	submit(t, s, "big", "")
	finishTriage(t, s, "big", work.TriageResult{Parts: parts("a", "b")})
	complete(t, s, get(t, s, "big").Parts[0].ID, work.Ending{State: work.StateSucceeded, PullRequestURL: "u1"})
	s.sql(t, `UPDATE works SET end_time = now() - interval '7 hours' WHERE parent = 'big' AND end_time IS NOT NULL`)

	notices, err := s.DueNotices(ctx)

	must(t, err)
	if len(notices) != 1 || notices[0].Kind != work.NoticeSplitWaiting {
		t.Errorf("notices = %+v", notices)
	}
}
