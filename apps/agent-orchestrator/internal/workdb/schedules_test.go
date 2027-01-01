package workdb

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
)

func schedulesOf(t *testing.T, list string) []repoconfig.Schedule {
	t.Helper()
	config, err := repoconfig.Parse([]byte("schedules: [" + list + "]"))
	must(t, err)
	return config.Schedules
}

const (
	daily   = `{name: daily, at: "00:00", issue: x}`
	another = `{name: another, at: "00:00", issue: x}`
)

func dueOf(t *testing.T, s *Store, list string) []work.Due {
	t.Helper()
	got, err := s.DueSchedules(ctx, schedulesOf(t, list))
	must(t, err)
	return got
}

// miss has the schedule's last time be some days ago, as if nothing had looked since.
func miss(t *testing.T, s *Store, name string, days int) {
	t.Helper()
	s.sql(t, `UPDATE schedules SET last_time = last_time - make_interval(days => $2) WHERE name = $1`, name, days)
}

func scheduled(d work.Due) work.Submission {
	return work.Submission{Issue: d.Issue, Schedule: d.Name, ScheduleTime: d.Time}
}

func TestAScheduleIsDueOnceForAllThatWasMissed(t *testing.T) {
	s := newStore(t)
	if got := dueOf(t, s, daily); len(got) != 0 {
		t.Fatalf("a new schedule makes up for the past: %+v", got)
	}
	miss(t, s, "daily", 3)

	got := dueOf(t, s, daily)
	if len(got) != 1 || got[0].Name != "daily" || got[0].Last.ID != "" || time.Since(got[0].Time) > 25*time.Hour {
		t.Fatalf("due = %+v", got)
	}
	// Until the work is stored.
	if again := dueOf(t, s, daily); len(again) != 1 {
		t.Fatalf("due = %+v", again)
	}
	added, err := s.Add(ctx, "w1", scheduled(got[0]))
	must(t, err)
	if added.Schedule != "daily" || get(t, s, "w1").Schedule != "daily" {
		t.Errorf("work = %+v", added)
	}
	if again := dueOf(t, s, daily); len(again) != 0 {
		t.Errorf("due again: %+v", again)
	}
	if _, err := s.Add(ctx, "w2", scheduled(got[0])); !errors.Is(err, work.ErrTaken) {
		t.Errorf("err = %v", err)
	}
}

func TestADueScheduleNamesTheLastWork(t *testing.T) {
	s := newStore(t)
	dueOf(t, s, daily+","+another)
	for i := range 2 {
		miss(t, s, "daily", 1)
		_, err := s.Add(ctx, fmt.Sprintf("w%d", i), scheduled(dueOf(t, s, daily+","+another)[0]))
		must(t, err)
	}
	s.sql(t, `UPDATE works SET create_time = now() - interval '1 day' WHERE id = 'w0'`)
	miss(t, s, "daily", 1)
	miss(t, s, "another", 1)

	got := dueOf(t, s, daily+","+another)
	if len(got) != 2 || got[0].Last.ID != "w1" || !got[0].Last.EndTime.IsZero() || got[1].Last.ID != "" {
		t.Fatalf("due = %+v", got)
	}
	must(t, s.SkipSchedule(ctx, "daily", got[0].Time))
	if got = dueOf(t, s, daily+","+another); len(got) != 1 || got[0].Name != "another" {
		t.Errorf("due after one was skipped = %+v", got)
	}
}

func TestAScheduleThatIsChangedOrComesBackMakesUpForNothing(t *testing.T) {
	s := newStore(t)
	dueOf(t, s, daily)
	miss(t, s, "daily", 2)
	if got := dueOf(t, s, `{name: daily, at: "00:00", days: [mon, wed, fri, sun], issue: x}`); len(got) != 0 {
		t.Errorf("due after another time was set: %+v", got)
	}
	dueOf(t, s, daily)
	miss(t, s, "daily", 2)
	// Another text is no other time.
	if got := dueOf(t, s, `{name: daily, at: "00:00", issue: y}`); len(got) != 1 || got[0].Issue != "y" {
		t.Errorf("due after another text was set: %+v", got)
	}
	dueOf(t, s, "")
	if got := dueOf(t, s, daily); len(got) != 0 {
		t.Errorf("due after it came back: %+v", got)
	}
}

func TestAScheduleStaysDueWhileTheQueueIsFull(t *testing.T) {
	s := newStore(t)
	dueOf(t, s, daily)
	miss(t, s, "daily", 1)
	for i := range maxQueuedUnasked {
		_, err := s.Add(ctx, fmt.Sprintf("i%d", i), forIssue(i+1, fmt.Sprint(i)))
		must(t, err)
	}
	if _, err := s.Add(ctx, "w", scheduled(dueOf(t, s, daily)[0])); !errors.Is(err, work.ErrFull) {
		t.Fatalf("err = %v", err)
	}
	if got := dueOf(t, s, daily); len(got) != 1 {
		t.Errorf("due = %+v", got)
	}
}

// Its pull request may be open for longer than work is kept.
func TestTheLastWorkOfAScheduleIsKeptWhileItsPullRequestMayBeOpen(t *testing.T) {
	s := newStore(t)
	dueOf(t, s, daily+","+another)
	old := func(id, schedule, url string, days int, merged bool) {
		add(t, s, id)
		s.sql(t, `UPDATE works SET state = 'succeeded', schedule = $2, pull_request_url = $3, create_time = now() - make_interval(days => $4),
			end_time = now() - make_interval(days => $4), merge_time = CASE WHEN $5 THEN now() END WHERE id = $1`, id, schedule, url, days, merged)
	}
	old("before", "daily", "https://x", 30, false)
	old("last", "daily", "https://x", 20, false)
	old("merged", "another", "https://x", 20, true)
	old("no-schedule-any-more", "gone", "https://x", 20, false)
	old("by-hand", "", "https://x", 20, false)

	must(t, s.Prune(ctx, 24*time.Hour))

	list, err := s.List(ctx)
	must(t, err)
	if len(list) != 1 || list[0].ID != "last" {
		t.Errorf("kept = %+v", list)
	}
}
