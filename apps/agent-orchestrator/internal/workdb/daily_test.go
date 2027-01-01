package workdb

import (
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func newLimitedStore(t *testing.T, limits work.DailyLimits) *Store {
	t.Helper()
	s := newStore(t)
	s.daily = limits
	return s
}

// yesterday moves all that was counted, and the runs, one day back.
func yesterday(t *testing.T, s *Store) {
	t.Helper()
	s.sql(t, `UPDATE days SET day = day - 1`)
	s.sql(t, `UPDATE runs SET start_time = start_time - interval '1 day'`)
}

func TestNewWorkWaitsForTheNextDayWhenEnoughWasBegun(t *testing.T) {
	s := newLimitedStore(t, work.DailyLimits{Works: 1, Tokens: 100, WorkTokens: 10})
	add(t, s, "w1")
	add(t, s, "w2")
	claim(t, s, "r1")
	// Going on with work that was begun is not counted again.
	crash(t, s)
	if c := claim(t, s, "r2"); c.Work.ID != "w1" {
		t.Fatalf("claimed %s", c.Work.ID)
	}
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateSucceeded}))

	nothingToClaim(t, s)
	if got := get(t, s, "w2"); got.State != work.StateQueued {
		t.Errorf("work = %+v", got)
	}

	yesterday(t, s)
	if c := claim(t, s, "r3"); c.Work.ID != "w2" {
		t.Errorf("claimed %s", c.Work.ID)
	}
}

// Work begins only while the day has room for all it may use, so the day's limit holds without work
// being cut off in the middle.
func TestNewWorkWaitsForTheNextDayWhenItCouldUseTooMuch(t *testing.T) {
	s := newLimitedStore(t, work.DailyLimits{Works: 10, Tokens: 100, WorkTokens: 40})
	for _, id := range []string{"w1", "w2", "w3"} {
		add(t, s, id)
	}
	if c := claim(t, s, "r1"); c.TokensLeftToday != 100 {
		t.Errorf("left = %d", c.TokensLeftToday)
	}
	must(t, s.AddUsage(ctx, "r1", 1, 30))
	crash(t, s)
	claim(t, s, "r2")
	// The second try counts too.
	must(t, s.AddUsage(ctx, "r2", 1, 30))
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateSucceeded}))
	if c := claim(t, s, "r3"); c.Work.ID != "w2" || c.TokensLeftToday != 40 {
		t.Errorf("claimed %s with %d left", c.Work.ID, c.TokensLeftToday)
	}
	must(t, s.AddUsage(ctx, "r3", 1, 1))
	must(t, s.Finish(ctx, "r3", work.Ending{State: work.StateSucceeded}))

	nothingToClaim(t, s)

	yesterday(t, s)
	claim(t, s, "r4")
}

// Only the run knows whether it needs the model: looking at CI does not.
func TestBegunWorkIsClaimedWithoutTokensLeft(t *testing.T) {
	s := newLimitedStore(t, work.DailyLimits{Works: 1, Tokens: 100, WorkTokens: 100})
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.AddUsage(ctx, "r1", 1, 130))
	crash(t, s)

	if c := claim(t, s, "r2"); c.Work.ID != "w1" || c.TokensLeftToday != -30 {
		t.Errorf("claimed %s with %d left", c.Work.ID, c.TokensLeftToday)
	}
}

func TestWorkThatIsPutOffGoesOnTheNextDay(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	add(t, s, "w2")
	claim(t, s, "r1")

	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued, NextDay: true, Error: "enough", FailureCode: "daily_limit"}))

	got := get(t, s, "w1")
	midnight := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	if got.State != work.StateQueued || !got.NotBefore.Equal(midnight) || got.Attempts != 0 || got.Error != "enough" || got.FailureCode != "daily_limit" {
		t.Errorf("work = %+v", got)
	}
	// It keeps nothing else waiting.
	if c := claim(t, s, "r2"); c.Work.ID != "w2" {
		t.Fatalf("claimed %s", c.Work.ID)
	}
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateSucceeded}))
	nothingToClaim(t, s)

	s.sql(t, `UPDATE works SET not_before = now() WHERE id = 'w1'`)
	if c := claim(t, s, "r3"); c.Work.ID != "w1" || c.Work.Error != "" || !c.Work.NotBefore.IsZero() {
		t.Errorf("claim = %+v", c)
	}
	// The day may have ended during the run: then there is nothing to wait for.
	s.sql(t, `UPDATE runs SET start_time = now() - interval '1 day' WHERE id = 'r3'`)
	must(t, s.Finish(ctx, "r3", work.Ending{State: work.StateQueued, NextDay: true}))
	claim(t, s, "r4")
}

func TestWorkThatIsPutOffCanBeCanceled(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued, NextDay: true}))

	if got, err := s.Cancel(ctx, "w1", "someone"); err != nil || got.State != work.StateCanceled {
		t.Errorf("work = %+v, err = %v", got, err)
	}
}
