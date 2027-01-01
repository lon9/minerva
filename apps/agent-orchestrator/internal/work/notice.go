package work

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
)

const (
	// noticeInterval is how often it is looked whether a person has to be told something, and noticeRetry
	// how long that rests after one could not be sent: the token may lack the permission.
	noticeInterval = time.Minute
	noticeRetry    = 15 * time.Minute
	// noticeTimeout bounds the sending of one notice.
	noticeTimeout = time.Minute
)

// NoticeKind is what a notice is about.
type NoticeKind string

const (
	// NoticeFailures and NoticeCredential mean that new work is stopped until a person resumes it.
	NoticeFailures   NoticeKind = "stopped_failures"
	NoticeCredential NoticeKind = "stopped_credential"
	NoticeDailyLimit NoticeKind = "daily_limit"
	NoticeLongWait   NoticeKind = "long_wait"
	// NoticeMergingStopped means that no pull request is merged by itself until a person resumes it.
	NoticeMergingStopped NoticeKind = "merging_stopped"
	// NoticePlanningStopped means that no defects are looked for until a person resumes it.
	NoticePlanningStopped NoticeKind = "planning_stopped"
	// NoticeSplitFailed means that a task that was split is given up.
	NoticeSplitFailed NoticeKind = "split_failed"
	// NoticeSplitWaiting means that a split task waits for a person to decide about the pull requests of its parts.
	NoticeSplitWaiting NoticeKind = "split_waiting"
)

// Notice is something that a person has to be told.
type Notice struct {
	Kind NoticeKind
	// Reason is why new work is stopped.
	Reason string
	// WorkID is the work that has waited the longest, with NoticeLongWait.
	WorkID string
	// Waiting is how much work waits for the next day, with NoticeDailyLimit.
	Waiting int
	Message codehost.Notice
}

// text is what the notice says. The repository may be public.
func (n Notice) text() string {
	switch n.Kind {
	case NoticeSplitFailed:
		return fmt.Sprintf("The task of work `%s` was split into parts, and is given up: a part was not merged, or something is still left.\n\n"+
			"`GET /works/%s` shows the parts.", n.WorkID, n.WorkID)
	case NoticeSplitWaiting:
		return fmt.Sprintf("The task of work `%s` waits for pull requests of its parts that are not merged by themselves.\n\n"+
			"`GET /works/%s` shows them. Merge them, or close one to give the task up.", n.WorkID, n.WorkID)
	case NoticePlanningStopped:
		return fmt.Sprintf("No defects are looked for any more: %s.\n\n"+
			"Other work goes on. `GET /status` shows what became of what was found. `POST /resume` starts the looking again.", n.Reason)
	case NoticeMergingStopped:
		return fmt.Sprintf("Pull requests are not merged by themselves any more: %s\n\n"+
			"Work goes on, and its pull requests wait for a person. When the default branch is in order, `POST /resume` has them merged again.", n.Reason)
	case NoticeDailyLimit:
		return fmt.Sprintf("The limit of the day is reached. Until the next day (UTC), %d pieces of work wait. They go on by themselves.\n\n"+
			"`DAILY_MAX_WORKS` and `DAILY_MAX_TOKENS` set the limit, and `GET /status` shows what was used.", n.Waiting)
	case NoticeLongWait:
		return fmt.Sprintf("Work `%s` has waited for its turn for more than 6 hours.\n\n"+
			"`GET /works` shows what is queued and what runs.", n.WorkID)
	}
	return fmt.Sprintf("New work is stopped: %s.\n\n"+
		"Work that was begun goes on. `GET /works` shows what failed and why. When that is solved, `POST /resume` starts new work again.", n.Reason)
}

// notify sends what is due, and returns how long to wait until the next look. The log has every notice,
// also one that cannot be sent.
func (m *Manager) notify() time.Duration {
	var due []Notice
	m.warn("look for notices", m.within(storeTimeout, func(ctx context.Context) (err error) {
		due, err = m.store.DueNotices(ctx)
		return err
	}))
	for _, notice := range due {
		m.alive(idleGrace)
		slog.Warn("a person has to know", "notice", notice.Kind, "work", notice.WorkID)
		notice.Message.Text = notice.text()
		var thread int
		err := m.within(noticeTimeout, func(ctx context.Context) (err error) {
			thread, err = m.runner.Notify(ctx, notice.Message)
			return err
		})
		m.warn("send a notice", err)
		recordErr := m.within(storeTimeout, func(ctx context.Context) error {
			return m.store.NoticeTried(ctx, notice.Message.ID, thread, err == nil)
		})
		m.warn("record a notice", recordErr)
		if err != nil || recordErr != nil {
			return noticeRetry
		}
	}
	return noticeInterval
}
