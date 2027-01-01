package workdb

import (
	"slices"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

// dueNotices returns the notices that are due, and fails the test unless they are of these kinds.
func dueNotices(t *testing.T, s *Store, want ...work.NoticeKind) []work.Notice {
	t.Helper()
	notices, err := s.DueNotices(ctx)
	must(t, err)
	var kinds []work.NoticeKind
	for _, notice := range notices {
		kinds = append(kinds, notice.Kind)
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("due = %v, want %v", kinds, want)
	}
	return notices
}

// tomorrow moves the record of the notices one day back.
func tomorrow(t *testing.T, s *Store) {
	t.Helper()
	s.sql(t, `UPDATE notices SET day = day - 1`)
}

func failInARow(t *testing.T, s *Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		fail(t, s, id)
	}
}

func TestAStopIsToldOnceADayUntilItIsResumed(t *testing.T) {
	s := newStore(t)
	dueNotices(t, s)
	add(t, s, "begun")
	claim(t, s, "r0")
	must(t, s.Finish(ctx, "r0", work.Ending{State: work.StateQueued}))
	s.sql(t, `UPDATE works SET not_before = now() + interval '1 hour' WHERE id = 'begun'`)
	failInARow(t, s, "w1", "w2", "w3")

	first := dueNotices(t, s, work.NoticeFailures)[0]
	if first.Reason != "3 pieces of work failed in a row" || first.Message.ID == "" || first.Message.ThreadID == "" ||
		first.Message.Again || first.Message.Thread != 0 || first.Message.Time.IsZero() {
		t.Errorf("notice = %+v", first)
	}
	// Until it is known to be sent, it is due again, as the same notice.
	again := dueNotices(t, s, work.NoticeFailures)[0]
	if again.Message.ID != first.Message.ID || !again.Message.Again || !again.Message.Time.Equal(first.Message.Time) {
		t.Errorf("again = %+v", again)
	}
	must(t, s.NoticeTried(ctx, first.Message.ID, 7, true))
	dueNotices(t, s)

	// Work that was begun goes on, and can fail too. It is the same stop.
	s.sql(t, `UPDATE works SET not_before = NULL`)
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateFailed}))
	dueNotices(t, s)

	tomorrow(t, s)
	next := dueNotices(t, s, work.NoticeFailures)[0]
	if next.Message.ID == first.Message.ID || next.Message.Again || next.Message.Thread != 7 || next.Message.ThreadID != first.Message.ThreadID {
		t.Errorf("next = %+v", next)
	}
	must(t, s.NoticeTried(ctx, next.Message.ID, 7, true))

	// A person who resumed takes it to be running: another stop is news, also on the same day.
	must(t, s.Resume(ctx, "someone"))
	dueNotices(t, s)
	failInARow(t, s, "w4", "w5", "w6")
	dueNotices(t, s, work.NoticeFailures)
}

func TestARefusedCredentialIsTold(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateFailed, Stop: "replace the key"}))

	if got := dueNotices(t, s, work.NoticeCredential)[0]; got.Reason != "replace the key" {
		t.Errorf("notice = %+v", got)
	}
}

// The credential is what a person has to replace, whatever fails afterwards.
func TestLaterFailuresDoNotHideARefusedCredential(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	add(t, s, "w2")
	s.sql(t, `UPDATE works SET start_time = now()`)
	s.sql(t, `UPDATE control SET failures = 5`)
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateFailed, Stop: "replace the key"}))
	claim(t, s, "r2")
	must(t, s.Finish(ctx, "r2", work.Ending{State: work.StateFailed}))

	if got := dueNotices(t, s, work.NoticeCredential)[0]; got.Reason != "replace the key" {
		t.Errorf("notice = %+v", got)
	}
}

func TestTheThreadIsKeptWhenTheNoticeWasNotSent(t *testing.T) {
	s := newStore(t)
	failInARow(t, s, "w1", "w2", "w3")
	first := dueNotices(t, s, work.NoticeFailures)[0]
	must(t, s.NoticeTried(ctx, first.Message.ID, 7, false))

	if got := dueNotices(t, s, work.NoticeFailures)[0]; got.Message.Thread != 7 || !got.Message.Again {
		t.Errorf("notice = %+v", got)
	}
}

func TestWhatAPersonStoppedIsNotTold(t *testing.T) {
	s := newStore(t)
	must(t, s.Pause(ctx, "paused by a person", "someone"))
	dueNotices(t, s)

	// Nor what a person has stopped in addition: that person has seen it.
	must(t, s.Resume(ctx, "someone"))
	failInARow(t, s, "w1", "w2", "w3")
	must(t, s.Pause(ctx, "paused by a person", "someone"))
	dueNotices(t, s)
}

func TestTheDailyLimitIsToldWhenWorkWaitsForIt(t *testing.T) {
	s := newLimitedStore(t, work.DailyLimits{Works: 1, Tokens: 100, WorkTokens: 10})
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))
	dueNotices(t, s)

	add(t, s, "w2")
	add(t, s, "w3")
	notice := dueNotices(t, s, work.NoticeDailyLimit)[0]
	if notice.Waiting != 2 {
		t.Errorf("notice = %+v", notice)
	}
	must(t, s.NoticeTried(ctx, notice.Message.ID, 7, true))
	add(t, s, "w4")
	dueNotices(t, s)
}

func TestTheDailyLimitIsToldForWorkThatWasPutOff(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	claim(t, s, "r1")
	must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateQueued, NextDay: true, FailureCode: "daily_limit"}))

	if got := dueNotices(t, s, work.NoticeDailyLimit)[0]; got.Waiting != 1 {
		t.Errorf("notice = %+v", got)
	}
}

func TestALongWaitIsTold(t *testing.T) {
	s := newStore(t)
	add(t, s, "w1")
	add(t, s, "w2")
	s.sql(t, `UPDATE works SET queued_time = now() - interval '5 hours'`)
	dueNotices(t, s)

	s.sql(t, `UPDATE works SET queued_time = now() - interval '7 hours' WHERE id = 'w2'`)
	if got := dueNotices(t, s, work.NoticeLongWait)[0]; got.WorkID != "w2" {
		t.Errorf("notice = %+v", got)
	}
}

// The wait only counts from when the work could have begun.
func TestWhatWasHeldBackHasNotWaited(t *testing.T) {
	old := `UPDATE works SET queued_time = now() - interval '20 hours'`

	t.Run("by a stop", func(t *testing.T) {
		s := newStore(t)
		add(t, s, "w1")
		s.sql(t, old)
		must(t, s.Pause(ctx, "paused by a person", "someone"))
		dueNotices(t, s)
		must(t, s.Resume(ctx, "someone"))
		dueNotices(t, s)
		s.sql(t, `UPDATE control SET held_time = now() - interval '7 hours'`)
		dueNotices(t, s, work.NoticeLongWait)
	})
	t.Run("by the daily limit", func(t *testing.T) {
		s := newLimitedStore(t, work.DailyLimits{Works: 1, Tokens: 100, WorkTokens: 10})
		add(t, s, "w1")
		claim(t, s, "r1")
		must(t, s.Finish(ctx, "r1", work.Ending{State: work.StateSucceeded}))
		add(t, s, "w2")
		s.sql(t, old)
		dueNotices(t, s, work.NoticeDailyLimit)
		yesterday(t, s)
		tomorrow(t, s)
		dueNotices(t, s)
	})
	t.Run("until the next day", func(t *testing.T) {
		s := newStore(t)
		add(t, s, "w1")
		s.sql(t, old)
		s.sql(t, `UPDATE works SET not_before = now() - interval '1 hour'`)
		dueNotices(t, s)
	})
}

func TestOldNoticesAreDeleted(t *testing.T) {
	s := newStore(t)
	failInARow(t, s, "w1", "w2", "w3")
	dueNotices(t, s, work.NoticeFailures)
	s.sql(t, `UPDATE notices SET day = day - 1000`)
	must(t, s.Prune(ctx, 24*time.Hour))

	var count int
	must(t, s.pool.QueryRow(ctx, `SELECT count(*) FROM notices`).Scan(&count))
	if count != 0 {
		t.Errorf("%d notices are left", count)
	}
}
