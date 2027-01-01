package workdb

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

const lease = time.Minute

var ctx = context.Background()

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, s *Store, id string) {
	t.Helper()
	_, err := s.Add(ctx, id, work.Submission{Issue: "issue of " + id, By: "someone"})
	must(t, err)
}

func claim(t *testing.T, s *Store, runID string) work.Claim {
	t.Helper()
	c, found, err := s.Claim(ctx, runID, lease)
	must(t, err)
	if !found {
		t.Fatal("nothing to claim")
	}
	return c
}

func get(t *testing.T, s *Store, id string) work.Work {
	t.Helper()
	w, err := s.Get(ctx, id)
	must(t, err)
	return w
}

// crash has the lease of the run in progress run out.
func crash(t *testing.T, s *Store) {
	t.Helper()
	s.sql(t, `UPDATE runs SET lease_until = now() - interval '1 second' WHERE state = 'running'`)
	if expired, err := s.Expire(ctx); err != nil || !expired {
		t.Fatalf("expired = %v, err = %v", expired, err)
	}
}

func TestWorkIsReadAfterARestart(t *testing.T) {
	url := newDatabase(t)
	first := openStore(t, url)
	must(t, first.Migrate(ctx))
	add(t, first, "w1")
	first.Close()

	second := openStore(t, url)
	must(t, second.Migrate(ctx))

	got := get(t, second, "w1")
	if got.State != work.StateQueued || got.Issue != "issue of w1" || got.RequestedBy != "someone" || got.CreateTime.IsZero() {
		t.Errorf("work = %+v", got)
	}
	if _, err := second.Get(ctx, "nope"); !errors.Is(err, work.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestAddWithTheSameKeyReturnsTheSameWork(t *testing.T) {
	s := newStore(t)
	var wg sync.WaitGroup
	ids := make([]string, 8)
	for i := range ids {
		wg.Go(func() {
			w, err := s.Add(ctx, fmt.Sprintf("w%d", i), work.Submission{Issue: "x", Key: "key"})
			if err != nil {
				t.Error(err)
			}
			ids[i] = w.ID
		})
	}
	wg.Wait()

	for _, id := range ids {
		if id != ids[0] {
			t.Fatalf("ids = %v", ids)
		}
	}
	if list, err := s.List(ctx); err != nil || len(list) != 1 || list[0].Issue != "" {
		t.Errorf("list = %+v, err = %v", list, err)
	}
}

func TestAddRefusesMoreThanTheQueueHolds(t *testing.T) {
	s := newStore(t)
	for i := range MaxQueued {
		add(t, s, fmt.Sprintf("w%d", i))
	}

	if _, err := s.Add(ctx, "more", work.Submission{Issue: "x"}); !errors.Is(err, work.ErrFull) {
		t.Fatalf("err = %v", err)
	}

	// What is running is not in the queue any more.
	claim(t, s, "r1")
	add(t, s, "more")
}

func TestOnlyOneRunIsInProgress(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	add(t, s, "w2")
	var wg sync.WaitGroup
	var mu sync.Mutex
	var claimed []string
	for i := range 8 {
		wg.Go(func() {
			c, found, err := s.Claim(ctx, fmt.Sprintf("r%d", i), lease)
			if err != nil {
				t.Error(err)
			}
			if found {
				mu.Lock()
				claimed = append(claimed, c.Work.ID)
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if !reflect.DeepEqual(claimed, []string{"w1"}) {
		t.Errorf("claimed = %v", claimed)
	}
}

func TestWorkOfACrashedRunIsTakenUpAgain(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	add(t, s, "w2")
	first := claim(t, s, "r1")
	if first.Work.Attempts != 1 || first.Base != (gitrepo.Base{}) || first.Publication != nil {
		t.Errorf("claim = %+v", first)
	}
	base := gitrepo.Base{Branch: "main", Commit: "abc"}
	publication := work.Publication{Commit: "def", PullRequest: codehost.PullRequest{
		Branch: "agent/w1", Title: "t", Checks: []codehost.Check{{Name: "test"}},
	}}
	must(t, s.SaveBase(ctx, "r1", base))
	must(t, s.SavePublication(ctx, "r1", publication))
	must(t, s.AddUsage(ctx, "r1", 2, 300))
	// Before its lease has run out, nobody takes it.
	if expired, err := s.Expire(ctx); err != nil || expired {
		t.Fatalf("expired = %v, err = %v", expired, err)
	}
	if _, found, err := s.Claim(ctx, "r2", lease); found || err != nil {
		t.Fatalf("found = %v, err = %v", found, err)
	}

	crash(t, s)
	second := claim(t, s, "r2")

	if second.Work.ID != "w1" || second.Work.Attempts != 2 || second.Work.Steps != 2 || second.Work.Tokens != 300 {
		t.Errorf("work = %+v", second.Work)
	}
	if second.Base != base || !reflect.DeepEqual(second.Publication, &publication) {
		t.Errorf("claim = %+v, publication = %+v", second, second.Publication)
	}
	// The first run, should it still live, changes nothing any more.
	for name, err := range map[string]error{
		"Renew":           s.Renew(ctx, "r1", lease),
		"SaveBase":        s.SaveBase(ctx, "r1", base),
		"SavePublication": s.SavePublication(ctx, "r1", publication),
		"Finish":          s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}),
	} {
		if !errors.Is(err, work.ErrLeaseLost) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	must(t, s.Renew(ctx, "r2", lease))
}

func TestARunWhoseLeaseHasRunOutMayNotRenewIt(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	s.sql(t, `UPDATE runs SET lease_until = now() - interval '1 second'`)

	if err := s.Renew(ctx, "r1", lease); !errors.Is(err, work.ErrLeaseLost) {
		t.Errorf("err = %v", err)
	}
}

func TestWorkThatKeepsCrashingFails(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	for i := range maxAttempts {
		claim(t, s, fmt.Sprintf("r%d", i))
		crash(t, s)
	}

	if got := get(t, s, "w1"); got.State != work.StateFailed || got.FailureCode != "stopped" || got.EndTime.IsZero() {
		t.Errorf("work = %+v", got)
	}
}

// Neither an update of the application nor an outage uses up the attempts.
func TestStoppedAndWaitingRunsDoNotCount(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued}))
	if got := get(t, s, "w1"); got.State != work.StateQueued || got.Attempts != 0 {
		t.Fatalf("work = %+v", got)
	}

	claim(t, s, "r2")
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateWaiting, Error: "away", Delay: time.Hour}))

	got := get(t, s, "w1")
	if left := time.Until(got.NotBefore); got.State != work.StateWaiting || got.Attempts != 0 || got.Error != "away" || left < 50*time.Minute || left > 70*time.Minute {
		t.Errorf("work = %+v", got)
	}
	add(t, s, "w2")
	if c := claim(t, s, "r3"); c.Work.ID != "w2" {
		t.Errorf("claimed %s", c.Work.ID)
	}
	must(t, s.Finish(ctx, "r3", work.Ending{State: work.StateSucceeded}))

	// The waits are the same at first, and grow up to a limit.
	for i, c := range []struct {
		outages int
		want    time.Duration
	}{{1, time.Hour}, {steadyOutages, time.Hour}, {steadyOutages + 1, 2 * time.Hour}, {maxOutages - 2, 32 * time.Hour}} {
		s.sql(t, `UPDATE works SET not_before = now(), outages = $1 WHERE id = 'w1'`, c.outages)
		run := fmt.Sprintf("again%d", i)
		claim(t, s, run)
		must(t, s.Finish(ctx, run, work.Ending{State: work.StateWaiting, Delay: time.Hour}))
		if left := time.Until(get(t, s, "w1").NotBefore); left < c.want-10*time.Minute || left > c.want+10*time.Minute {
			t.Errorf("after %d outages the wait is %s", c.outages, left)
		}
	}
}

func TestAnOutageThatDoesNotEndFailsTheWork(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	s.sql(t, `UPDATE works SET outages = $1`, maxOutages-1)
	claim(t, s, "r1")

	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateWaiting, Error: "away", FailureCode: "outage"}))

	if got := get(t, s, "w1"); got.State != work.StateFailed || got.FailureCode != "outage" {
		t.Errorf("work = %+v", got)
	}
}

func TestCancel(t *testing.T) {
	s := newStore(t)
	add(t, s, "queued")
	if got, err := s.Cancel(ctx, "queued", "me"); err != nil || got.State != work.StateCanceled {
		t.Errorf("work = %+v, err = %v", got, err)
	}
	if _, err := s.Cancel(ctx, "queued", "me"); !errors.Is(err, work.ErrEnded) {
		t.Errorf("err = %v", err)
	}
	if _, err := s.Cancel(ctx, "nope", "me"); !errors.Is(err, work.ErrNotFound) {
		t.Errorf("err = %v", err)
	}

	// The run hears of it, and keeps its lease to clean up.
	add(t, s, "running")
	claim(t, s, "r1")
	if got, err := s.Cancel(ctx, "running", "me"); err != nil || got.State != work.StateRunning {
		t.Errorf("work = %+v, err = %v", got, err)
	}
	for range 2 {
		if err := s.Renew(ctx, "r1", lease); !errors.Is(err, work.ErrCanceled) {
			t.Errorf("err = %v", err)
		}
	}
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued}))
	if got := get(t, s, "running"); got.State != work.StateCanceled {
		t.Errorf("work = %+v", got)
	}

	// It is not taken up again if its run crashes.
	add(t, s, "crashed")
	claim(t, s, "r2")
	_, err := s.Cancel(ctx, "crashed", "me")
	must(t, err)
	crash(t, s)
	if got := get(t, s, "crashed"); got.State != work.StateCanceled {
		t.Errorf("work = %+v", got)
	}
}

func fail(t *testing.T, s *Store, id string) {
	t.Helper()
	add(t, s, id)
	claim(t, s, "run-"+id)
	must(t, s.Finish(ctx, "run-"+id, work.Ending{State: work.StateFailed, Error: "x", FailureCode: "refused"}))
}

func paused(t *testing.T, s *Store) bool {
	t.Helper()
	status, err := s.Status(ctx)
	must(t, err)
	return status.Paused
}

func TestFailuresInARowStopNewWork(t *testing.T) {
	url := newDatabase(t)
	s := openStore(t, url)
	must(t, s.Migrate(ctx))
	fail(t, s, "f1")
	fail(t, s, "f2")
	add(t, s, "good")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))
	fail(t, s, "f3")
	fail(t, s, "f4")
	if paused(t, s) {
		t.Fatal("a success in between did not count")
	}

	fail(t, s, "f5")

	// Also after a restart. New work is accepted, but not started.
	s = openStore(t, url)
	must(t, s.Migrate(ctx))
	if !paused(t, s) {
		t.Fatal("not paused")
	}
	add(t, s, "w1")
	if _, found, err := s.Claim(ctx, "r2", lease); found || err != nil {
		t.Fatalf("found = %v, err = %v", found, err)
	}

	must(t, s.Resume(ctx, "me"))
	claim(t, s, "r3")
	must(t, s.Finish(ctx, "r3", work.Ending{State: work.StateFailed}))
	if paused(t, s) {
		t.Error("resuming did not start the count again")
	}
}

func TestPauseLetsBegunWorkGoOn(t *testing.T) {
	s := newStore(t)
	add(t, s, "begun")
	add(t, s, "new")
	claim(t, s, "r1")
	must(t, s.Pause(ctx, "by hand", "me"))
	crash(t, s)

	if c := claim(t, s, "r2"); c.Work.ID != "begun" {
		t.Errorf("claimed %s", c.Work.ID)
	}
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateSucceeded}))
	if _, found, err := s.Claim(ctx, "r3", lease); found || err != nil {
		t.Errorf("found = %v, err = %v", found, err)
	}
}

func TestACredentialThatIsNotAcceptedStopsNewWorkAtOnce(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")

	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateFailed, Stop: "replace the key"}))

	if status, err := s.Status(ctx); err != nil || !status.Paused || status.PauseReason != "replace the key" {
		t.Errorf("status = %+v, err = %v", status, err)
	}
}

func TestLeftoversAreThePlacesOfEndedRuns(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	kept, closed := workplace.Workplace{TaskID: "t1", WorkspaceID: "w1"}, workplace.Workplace{TaskID: "t2"}
	must(t, s.AddPlace(ctx, "r1", workplace.Workplace{TaskID: "t1"}))
	must(t, s.AddPlace(ctx, "r1", kept))
	must(t, s.AddPlace(ctx, "r1", closed))
	must(t, s.RemovePlace(ctx, "r1", closed))
	if left, err := s.Leftovers(ctx); err != nil || len(left) != 0 {
		t.Fatalf("left = %+v, err = %v", left, err)
	}

	crash(t, s)

	left, err := s.Leftovers(ctx)
	if err != nil || !reflect.DeepEqual(left, []work.Leftover{{RunID: "r1", Place: kept}}) {
		t.Fatalf("left = %+v, err = %v", left, err)
	}
	must(t, s.RemovePlace(ctx, "r1", kept))
	if left, err := s.Leftovers(ctx); err != nil || len(left) != 0 {
		t.Errorf("left = %+v, err = %v", left, err)
	}
}

func TestStatus(t *testing.T) {
	s := newStore(t)
	add(t, s, "done")
	claim(t, s, "r1")
	must(t, s.AddUsage(ctx, "r1", 3, 500))
	s.sql(t, `UPDATE runs SET start_time = now() - interval '60 seconds'`)
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded, PullRequestURL: "https://example.invalid/1"}))
	fail(t, s, "bad")
	add(t, s, "queued")
	s.sql(t, `UPDATE works SET queued_time = now() - interval '90 seconds' WHERE id = 'queued'`)

	got, err := s.Status(ctx)

	must(t, err)
	if got.OldestQueuedSeconds < 90 || got.OldestQueuedSeconds > 100 {
		t.Errorf("oldest = %d", got.OldestQueuedSeconds)
	}
	got.OldestQueuedSeconds = 0
	want := work.Status{
		Works:    map[work.State]int{work.StateSucceeded: 1, work.StateFailed: 1, work.StateQueued: 1},
		Failures: map[string]int{"refused": 1}, TodayStarted: 2, TodayTokens: 500,
		DailyWorks: roomy.Works, DailyTokens: roomy.Tokens, AverageSeconds: 30, AverageTokens: 250, Proposals: map[work.Outcome]int{}, Splits: map[work.State]int{}, Running: []string{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status = %+v", got)
	}
	if done := get(t, s, "done"); done.PullRequestURL != "https://example.invalid/1" {
		t.Errorf("work = %+v", done)
	}
}

func TestPruneKeepsOpenWorkAndTheSums(t *testing.T) {
	s := newStore(t)
	fail(t, s, "old")
	add(t, s, "recent")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))
	add(t, s, "running")
	claim(t, s, "r2")
	add(t, s, "queued")
	s.sql(t, `UPDATE works SET create_time = now() - interval '1 year', start_time = now() - interval '1 year' WHERE id <> 'recent'`)
	s.sql(t, `UPDATE works SET end_time = now() - interval '91 days' WHERE id = 'old'`)
	s.sql(t, `INSERT INTO days (day) VALUES (current_date - 300), (current_date - 400)`)

	must(t, s.Prune(ctx, 90*24*time.Hour))

	if _, err := s.Get(ctx, "old"); !errors.Is(err, work.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	for _, id := range []string{"recent", "running", "queued"} {
		get(t, s, id)
	}
	var days, failed int
	must(t, s.pool.QueryRow(ctx, `SELECT count(*), sum(failed) FROM days`).Scan(&days, &failed))
	if days != 2 || failed != 1 {
		t.Errorf("days = %d, failed = %d", days, failed)
	}
}

func TestAnUpdateOfTheSchemaThatIsCutOffGoesOn(t *testing.T) {
	s := openStore(t, newDatabase(t))
	first := []string{`CREATE TABLE a (n integer)`, `CREATE TABLE b (n integer); SELECT 1/0`}
	if err := s.migrate(ctx, first); err == nil || !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("err = %v", err)
	}

	first[1] = `CREATE TABLE b (n integer)`
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := s.migrate(ctx, first); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	s.sql(t, `INSERT INTO b SELECT 1 FROM a`)
	if err := s.migrate(ctx, first[:1]); err == nil {
		t.Error("an older version used the database of a newer one")
	}
}

func TestOpenDoesNotRepeatTheURL(t *testing.T) {
	for _, c := range [][2]string{{"postgres://u:sentinel@h:port/db", ""}, {"postgres://u:sentinel@h/db", "no certificate"}} {
		if _, err := Open(ctx, c[0], c[1], roomy, work.Concurrency{}); err == nil || strings.Contains(err.Error(), "sentinel") {
			t.Errorf("err = %v", err)
		}
	}
}
