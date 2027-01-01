package workdb

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// newParallelStore returns a Store that runs that many pieces of work at once, unasked of which nobody asked for.
func newParallelStore(t *testing.T, works, unasked int) *Store {
	t.Helper()
	s := newStore(t)
	s.concurrency = work.Concurrency{Works: works, Unasked: unasked}
	return s
}

func nothing(t *testing.T, s *Store) {
	t.Helper()
	if c, found, err := s.Claim(ctx, "none", lease); err != nil || found {
		t.Fatalf("claimed %s, found = %v, err = %v", c.Work.ID, found, err)
	}
}

// proposed adds the work of a defect that a plan found.
func proposed(t *testing.T, s *Store, id string) {
	t.Helper()
	add(t, s, id)
	s.sql(t, `UPDATE works SET requested_by = 'planner', kind = 'defect' WHERE id = $1`, id)
}

func TestAsManyRunsAsSetAreClaimed(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	add(t, s, "w2")
	add(t, s, "w3")

	first, second := claim(t, s, "r1"), claim(t, s, "r2")

	if first.Work.ID == second.Work.ID {
		t.Errorf("claimed %s twice", first.Work.ID)
	}
	nothing(t, s)
}

func TestClaimsAtOnceDoNotGoOverTheNumber(t *testing.T) {
	url := newDatabase(t)
	stores := []*Store{openStore(t, url), openStore(t, url)}
	must(t, stores[0].Migrate(ctx))
	for _, id := range []string{"w1", "w2", "w3", "w4", "w5", "w6", "w7", "w8"} {
		add(t, stores[0], id)
	}
	for _, s := range stores {
		s.concurrency = work.Concurrency{Works: 3, Unasked: 1}
	}
	var claimed sync.Map
	var calls sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		s := stores[i%2]
		calls.Go(func() {
			c, found, err := s.Claim(ctx, "r"+string(rune('a'+i)), lease)
			if found {
				claimed.Store(c.Work.ID, true)
			}
			errs <- err
		})
	}
	calls.Wait()
	close(errs)

	for err := range errs {
		must(t, err)
	}
	count := 0
	claimed.Range(func(any, any) bool { count++; return true })
	if count != 3 {
		t.Errorf("claimed %d pieces of work", count)
	}
}

func TestALowerNumberStartsNothingUntilThereIsRoom(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	add(t, s, "w2")
	add(t, s, "w3")
	claim(t, s, "r1")
	claim(t, s, "r2")

	s.concurrency.Works = 1
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))

	nothing(t, s)
}

// Whatever the code does, one piece of work is not run twice at once.
func TestAWorkHasOneRunAtATime(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	claim(t, s, "r1")

	_, err := s.pool.Exec(ctx, `INSERT INTO runs (id, work_id, state, lease_until) VALUES ('r2', 'w1', 'running', now())`)

	if err == nil {
		t.Error("a second run was stored")
	}
}

func TestAllRunsThatStoppedAreQueuedAgain(t *testing.T) {
	s := newParallelStore(t, 3, 1)
	add(t, s, "w1")
	add(t, s, "w2")
	add(t, s, "w3")
	claim(t, s, "r1")
	claim(t, s, "r2")
	claim(t, s, "r3")
	s.sql(t, `UPDATE runs SET lease_until = now() - interval '1 second' WHERE id <> 'r3'`)

	expired, err := s.Expire(ctx)

	must(t, err)
	if !expired {
		t.Fatal("nothing expired")
	}
	for id, state := range map[string]work.State{"w1": work.StateQueued, "w2": work.StateQueued, "w3": work.StateRunning} {
		if got := get(t, s, id); got.State != state {
			t.Errorf("%s is %s", id, got.State)
		}
	}
}

// A defect that waits first in line must not hide what a person asked for.
func TestWorkThatNobodyAskedForTakesOnlyItsShare(t *testing.T) {
	s := newParallelStore(t, 3, 1)
	proposed(t, s, "defect1")
	proposed(t, s, "defect2")
	add(t, s, "asked")
	s.sql(t, `UPDATE works SET priority = 'high' WHERE id LIKE 'defect%'`)

	first, second := claim(t, s, "r1"), claim(t, s, "r2")

	got := []string{first.Work.ID, second.Work.ID}
	if !slices.Equal(got, []string{"defect1", "asked"}) {
		t.Errorf("claimed %v", got)
	}
	nothing(t, s)
}

func TestALookForDefectsIsNotAskedForEither(t *testing.T) {
	s := newParallelStore(t, 3, 1)
	proposed(t, s, "defect")
	add(t, s, "plan")
	s.sql(t, `UPDATE works SET kind = 'plan', requested_by = 'schedule:plan' WHERE id = 'plan'`)
	claim(t, s, "r1")

	nothing(t, s)
}

func TestADefectWhoseCorrectionAPersonAskedForIsAskedFor(t *testing.T) {
	s := newParallelStore(t, 3, 1)
	proposed(t, s, "running")
	proposed(t, s, "corrected")
	s.sql(t, `UPDATE works SET priority = 'high' WHERE id = 'running'`)
	claim(t, s, "r1")
	s.sql(t, `INSERT INTO revisions (work_id, number, request, requested_by, pull_request, reviews)
		VALUES ('corrected', 1, 'change it', 'somebody', 1, '{1}')`)

	if c := claim(t, s, "r2"); c.Work.ID != "corrected" {
		t.Errorf("claimed %s", c.Work.ID)
	}
}

func TestWhatRunsInProgressMayUseIsKeptFree(t *testing.T) {
	s := newParallelStore(t, 3, 1)
	s.daily = work.DailyLimits{Works: 10, Tokens: 100, WorkTokens: 40}
	add(t, s, "w1")
	add(t, s, "w2")
	add(t, s, "w3")
	if first := claim(t, s, "r1"); first.TokensLeftToday != 100 || first.TokensReserved != 0 {
		t.Errorf("first: left %d, reserved %d", first.TokensLeftToday, first.TokensReserved)
	}
	must(t, s.AddUsage(ctx, "r1", 1, 10))

	// 10 were used, and the first may use 30 more.
	if second := claim(t, s, "r2"); second.TokensLeftToday != 60 || second.TokensReserved != 30 {
		t.Errorf("second: left %d, reserved %d", second.TokensLeftToday, second.TokensReserved)
	}
	// 20 are left beside what the two may use.
	nothing(t, s)
}

func TestWorkThatWaitsForTokensOfOtherRunsGoesOnLaterTheSameDay(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	claim(t, s, "r1")

	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued, Delay: time.Minute}))

	got := get(t, s, "w1")
	if wait := time.Until(got.NotBefore); got.State != work.StateQueued || got.Attempts != 0 || wait <= 0 || wait > time.Minute {
		t.Errorf("work = %+v", got)
	}
	nothing(t, s)
}

func TestStatusNamesTheWorkThatIsRunning(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	add(t, s, "w2")
	add(t, s, "w3")
	claim(t, s, "r1")
	claim(t, s, "r2")

	status, err := s.Status(ctx)

	must(t, err)
	if !slices.Equal(status.Running, []string{"w1", "w2"}) {
		t.Errorf("running = %v", status.Running)
	}
}

func TestARunLearnsThatMergingStoppedSinceItBegan(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	c := claim(t, s, "r1")
	if stopped, err := s.MergingStopped(ctx); err != nil || stopped || c.MergingStopped {
		t.Fatalf("stopped = %v, %v, err = %v", stopped, c.MergingStopped, err)
	}

	must(t, s.SettleWatch(ctx, "another", work.Verdict{Done: true, Stop: "CI failed"}))

	if stopped, err := s.MergingStopped(ctx); err != nil || !stopped {
		t.Errorf("stopped = %v, err = %v", stopped, err)
	}
}

// Two triages at once read each other's work before either has named it: the dependencies must not form a circle.
func TestTriagesAtOnceMakeNoCircleOfDependencies(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	must(t, s.SetTriage(ctx, true))
	add(t, s, "w1")
	add(t, s, "w2")
	claim(t, s, "r1")
	claim(t, s, "r2")

	for run, other := range map[string]string{"r1": "w2", "r2": "w1"} {
		must(t, s.Finish(ctx, run, work.Ending{State: work.StateQueued, Triage: &work.TriageResult{Done: true, DependsOn: []string{other}}}))
	}

	if first, second := get(t, s, "w1"), get(t, s, "w2"); len(first.DependsOn)+len(second.DependsOn) != 1 {
		t.Errorf("w1 depends on %v, w2 on %v", first.DependsOn, second.DependsOn)
	}
}

// What is done between the runs saw the work before the run began, and writes after it did.
func TestWhatIsDoneBetweenRunsLeavesARunningWorkAlone(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "w1")
	claim(t, s, "r1")
	running := func(what string) {
		t.Helper()
		if got := get(t, s, "w1"); got.State != work.StateRunning {
			t.Errorf("after %s: %s", what, got.State)
		}
	}

	// follow found the pull request closed, or merged, while the work waited for an answer that has come.
	must(t, s.SettleMerge(ctx, "w1", false, ""))
	running("a closed pull request")
	must(t, s.SettleMerge(ctx, "w1", true, "head"))
	running("a merged pull request")
	// review saw a request while the work had ended.
	if err := s.Revise(ctx, "w1", []int64{1}, work.Revision{Text: "change it", RequestedBy: "somebody", PullRequest: 1}); !errors.Is(err, work.ErrTaken) {
		t.Errorf("revise: err = %v", err)
	}
	running("a review")
	// watch looked at a merge.
	must(t, s.SettleWatch(ctx, "w1", work.Verdict{Done: true}))
	running("a watch")
	// deliver asks which questions wait for a reply.
	if open, err := s.OpenQuestions(ctx); err != nil || len(open) != 0 {
		t.Errorf("open questions = %+v, err = %v", open, err)
	}

	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))
}

func TestThePartsOfWorkThatNobodyAskedForTakeItsShare(t *testing.T) {
	s := newParallelStore(t, 3, 1)
	must(t, s.SetTriage(ctx, true))
	proposed(t, s, "defect")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued, Triage: &work.TriageResult{
		Done: true, Parts: []work.NewPart{{Title: "one", Issue: "one"}, {Title: "two", Issue: "two"}},
	}}))
	must(t, s.SetTriage(ctx, false))
	part := claim(t, s, "r2")
	if part.Work.Parent != "defect" {
		t.Fatalf("claimed %+v", part.Work)
	}
	proposed(t, s, "another")
	add(t, s, "asked")

	if c := claim(t, s, "r3"); c.Work.ID != "asked" {
		t.Errorf("claimed %s", c.Work.ID)
	}
	nothing(t, s)
}

func TestALookForDefectsEndsWhileOtherWorkRuns(t *testing.T) {
	s := newParallelStore(t, 2, 1)
	add(t, s, "asked")
	add(t, s, "plan")
	s.sql(t, `UPDATE works SET kind = 'plan', requested_by = 'schedule:plan' WHERE id = 'plan'`)
	claim(t, s, "r1")
	claim(t, s, "r2")
	runs := map[string]string{}
	rows, err := s.pool.Query(ctx, `SELECT work_id, id FROM runs WHERE state = 'running'`)
	must(t, err)
	var workID, runID string
	_, err = pgx.ForEachRow(rows, []any{&workID, &runID}, func() error { runs[workID] = runID; return nil })
	must(t, err)

	must(t, s.Finish(ctx, runs["plan"], work.Ending{State: work.StateSucceeded, Plan: &work.PlanResult{
		Area: ".", Digest: "d", Proposals: []work.NewProposal{{File: "a.go", Title: "a defect", Issue: "fix it"}},
	}}))

	if got := get(t, s, "asked"); got.State != work.StateRunning {
		t.Errorf("asked is %s", got.State)
	}
	// The plan's share is free for what it found.
	if c := claim(t, s, "r3"); c.Work.Kind != work.KindDefect {
		t.Errorf("claimed %+v", c.Work)
	}
}
