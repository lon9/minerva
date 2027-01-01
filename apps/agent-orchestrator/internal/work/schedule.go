package work

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
)

// Due is a schedule whose time has come. If several times have, while nothing looked, it is the last of them.
type Due struct {
	repoconfig.Schedule
	Time time.Time
	// Last is the work that the schedule began last. Its ID is empty if there is none.
	Last Work
}

// schedule begins the work whose time has come, and returns how long to wait until the next look. What cannot begin
// now, such as because too much is queued, is due again then.
func (m *Manager) schedule() time.Duration {
	var settings Settings
	if err := m.within(intakeTimeout, func(ctx context.Context) (err error) {
		settings, err = m.runner.Settings(ctx)
		return err
	}); err != nil {
		m.warn("read the repository's settings", err)
		return intakeDelay(err)
	}
	m.warn("record whether tasks are triaged", m.within(storeTimeout, func(ctx context.Context) error {
		return m.store.SetTriage(ctx, settings.Triage)
	}))
	var due []Due
	if err := m.within(storeTimeout, func(ctx context.Context) (err error) {
		due, err = m.store.DueSchedules(ctx, settings.Schedules)
		return err
	}); err != nil {
		m.warn("look which schedules are due", err)
		return intakeInterval
	}
	wait := intakeInterval
	for _, d := range due {
		m.alive(idleGrace)
		err := m.begin(d)
		if errors.Is(err, ErrFull) {
			return wait
		}
		if err != nil && !errors.Is(err, ErrTaken) {
			// The others do not wait for it.
			m.warn("begin scheduled work", err)
			wait = max(wait, intakeDelay(err))
		}
	}
	return wait
}

// begin begins the work, unless what the schedule began last is still open: the change would be made twice.
func (m *Manager) begin(due Due) error {
	open, err := m.stillOpen(due.Last)
	if err != nil {
		return err
	}
	return m.within(storeTimeout, func(ctx context.Context) error {
		if open {
			slog.Info("a schedule is skipped: its last work or pull request is still open", "schedule", due.Name, "last", due.Last.ID)
			return m.store.SkipSchedule(ctx, due.Name, due.Time)
		}
		submission := Submission{Issue: due.Issue, By: "schedule:" + due.Name, Schedule: due.Name, ScheduleTime: due.Time}
		if due.Name == repoconfig.PlanSchedule {
			submission.Kind = KindPlan
		}
		added, err := m.accept(ctx, scheduledID(due), submission)
		if err == nil {
			slog.Info("work begun by a schedule", "work", added.ID, "schedule", due.Name)
		}
		return err
	})
}

// stillOpen says whether the work has not ended or its pull request waits for a person.
func (m *Manager) stillOpen(last Work) (bool, error) {
	switch {
	case last.ID == "":
		return false, nil
	case last.EndTime.IsZero():
		return true, nil
	case last.PullRequestURL == "", !last.MergeTime.IsZero():
		return false, nil
	}
	var merge Merge
	err := m.within(followTimeout, func(ctx context.Context) (err error) {
		merge, _, err = m.runner.Merge(ctx, last)
		return err
	})
	return merge == MergeOpen, err
}

// scheduledID is, like markedID, the same each time.
func scheduledID(due Due) string {
	sum := sha256.Sum256([]byte("schedule " + due.Name + " " + due.Time.UTC().Format(time.RFC3339)))
	return hex.EncodeToString(sum[:8])
}
