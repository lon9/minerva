package work

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

const (
	// outageDelay is how long the first wait for a service that is away takes. The store has it grow.
	outageDelay = time.Minute
	// reservedDelay is how long work waits whose tokens runs in progress may use.
	reservedDelay = time.Minute
	// finishRetry is how often storing the end of a run is tried again.
	finishRetry = 2 * time.Second
	// answerWithin is how long a question waits for its answer.
	answerWithin = 7 * 24 * time.Hour
	// renewalsPerLease leaves room for some that fail.
	renewalsPerLease = 5
	// slotPoll is how often a run that waits for a workspace asks again, or one that cannot give one back
	// tries again. freeTries is how many of those tries fail before the log says so.
	slotPoll  = time.Second
	freeTries = 3
)

// lease follows whether a run is still in charge.
type lease struct {
	store    Store
	runID    string
	duration time.Duration

	mu sync.Mutex
	// until is when the lease ends, by this process's clock and never later than by the store's.
	until time.Time
}

// renew extends the lease. The error is ErrLeaseLost or ErrCanceled if the run has to stop. Another
// one means that the store did not answer.
func (l *lease) renew(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	asked := time.Now()
	err := l.store.Renew(ctx, l.runID, l.duration)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil {
		l.until = asked.Add(l.duration)
		return nil
	}
	if !errors.Is(err, ErrLeaseLost) && !errors.Is(err, ErrCanceled) && !time.Now().Before(l.until) {
		return fmt.Errorf("%w: %w", ErrLeaseLost, err)
	}
	return err
}

func (l *lease) ended() bool { return l.left() <= 0 }

// left is how long the lease lasts if it is not renewed.
func (l *lease) left() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Until(l.until)
}

// execute does one run and stores how it ended. ctx ends when the run has to stop, and run.stop ends it.
func (m *Manager) execute(ctx context.Context, run *running, claim Claim) {
	log := slog.With("work", claim.Work.ID, "run", claim.RunID)
	log.Info("run started", "attempt", claim.Work.Attempts)

	held := run.lease
	journal := &journal{store: m.store, runID: claim.RunID, lease: held, log: log, redact: m.storable}
	renewing := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(renewing)
		m.keep(ctx, held, run.stop, finished, log)
	}()

	result, err := m.call(ctx, claim, journal)
	// The lease is kept until here: the runner was still cleaning up.
	close(finished)
	<-renewing

	m.finish(run, held, journal, m.ending(ctx, result, err), log)
}

// keep renews the lease until the run has finished, and stops the run if it may not go on. It goes on
// renewing for a run that was canceled or is shutting down, which still has to clean up.
func (m *Manager) keep(ctx context.Context, held *lease, stop context.CancelCauseFunc, finished <-chan struct{}, log *slog.Logger) {
	ticker := time.NewTicker(m.options.Lease / renewalsPerLease)
	defer ticker.Stop()
	// Watched apart from the renewals, which may hang: another process takes the work over when the lease
	// has run out.
	go func() {
		for {
			left := held.left()
			if left <= 0 {
				stop(ErrLeaseLost)
				return
			}
			select {
			case <-finished:
				return
			case <-time.After(left):
			}
		}
	}()
	for {
		select {
		case <-finished:
			return
		case <-ticker.C:
		}
		err := held.renew(context.WithoutCancel(ctx))
		switch {
		case errors.Is(err, ErrLeaseLost), errors.Is(err, ErrCanceled):
			stop(err)
		case err != nil:
			log.Warn("renew the lease", "error", m.storable(err.Error()))
		}
	}
}

// call runs the Runner within the time limit and turns a panic into an error.
func (m *Manager) call(ctx context.Context, claim Claim, journal Journal) (result Result, err error) {
	ctx, cancel := context.WithTimeoutCause(ctx, m.options.Timeout, ErrTookTooLong)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("runner panicked: %v", p)
		}
		if err != nil && errors.Is(context.Cause(ctx), ErrTookTooLong) {
			err = fault.Mark(fmt.Errorf("%w: %w", ErrTookTooLong, err), fault.Permanent)
		}
	}()
	return m.runner.Run(ctx, claim, journal)
}

// ending is what the end of a run means for its work. ctx is the run's, without its time limit.
func (m *Manager) ending(ctx context.Context, result Result, err error) Ending {
	switch {
	case err == nil && result.Triage != nil:
		return Ending{State: StateQueued, Triage: m.storableTriage(result.Triage)}
	case err == nil && result.Split != nil && result.Split.Failure != "":
		return Ending{State: StateFailed, FailureCode: result.Split.Failure, Error: "what was split is not done", Split: result.Split}
	case err == nil && result.Split != nil && len(result.Split.Parts) > 0:
		return Ending{State: StateWaiting, WaitFor: WaitingForChildren,
			Split: &SplitResult{Parts: m.storableTriage(&TriageResult{Parts: result.Split.Parts}).Parts}}
	case err == nil && result.Split != nil:
		return Ending{State: StateSucceeded, Merged: true, Split: result.Split}
	case err == nil && result.Question != nil:
		// Also while the process stops: the question is worth what the run cost.
		return Ending{State: StateWaiting, WaitFor: WaitingForHuman, Delay: answerWithin, Question: &Question{
			Text: m.storable(result.Question.Text), Progress: m.storable(result.Question.Progress), Commit: result.Question.Commit,
		}}
	case err == nil && result.LookAgain > 0:
		return Ending{State: StateWaiting, WaitFor: WaitingForCI, Delay: result.LookAgain, PullRequestURL: result.PullRequestURL}
	case err == nil:
		return Ending{State: StateSucceeded, PullRequestURL: result.PullRequestURL, CI: result.CI, Merged: result.Merged,
			MergeNote: result.MergeNote, MergedCommit: result.MergedCommit, Edited: result.Edited, Plan: result.Plan}
	}
	ending := m.failed(ctx, result, err)
	// A triage that did not end, whatever ended it, does not count as a beginning of the work.
	if result.Triage != nil {
		ending.Triage = &TriageResult{}
	}
	return ending
}

// failed is what an error of a run means for its work.
func (m *Manager) failed(ctx context.Context, result Result, err error) Ending {
	text := m.storable(err.Error())
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, ErrCanceled), errors.Is(err, ErrCanceled):
		return Ending{State: StateCanceled}
	case errors.Is(err, ErrPullRequestClosed):
		return Ending{State: StateCanceled, Error: text, PullRequestURL: result.PullRequestURL}
	case errors.Is(err, codehost.ErrIssueNotReady):
		// A person took it back. It says nothing about the application, so it is no failure.
		return Ending{State: StateCanceled, Error: text, NotBegun: true}
	case m.ctx.Err() != nil, errors.Is(cause, ErrLeaseLost), errors.Is(err, ErrLeaseLost):
		// Not the work's fault. If the lease is lost, the store does not take this ending.
		return Ending{State: StateQueued}
	}
	if errors.Is(err, ErrTokensReserved) {
		return Ending{State: StateQueued, Delay: reservedDelay, Error: text}
	}
	if errors.Is(err, ErrDailyLimit) {
		return Ending{State: StateQueued, NextDay: true, Error: text, FailureCode: FailureDailyLimit}
	}
	switch fault.KindOf(err) {
	case fault.Temporary:
		return Ending{State: StateWaiting, WaitFor: WaitingForService, Error: text, Delay: outageDelay, FailureCode: FailureOutage}
	case fault.Credential:
		return Ending{State: StateFailed, Error: text, FailureCode: FailureCredential,
			Stop: "a credential was not accepted: replace it, then resume"}
	}
	return Ending{State: StateFailed, Error: text, FailureCode: m.options.FailureCode(err), PullRequestURL: result.PullRequestURL, CI: result.CI, Plan: result.Plan}
}

// storableTriage is the triage as the store takes it.
func (m *Manager) storableTriage(result *TriageResult) *TriageResult {
	stored := *result
	stored.Reason = m.storable(stored.Reason)
	stored.Parts = make([]NewPart, len(result.Parts))
	for i, part := range result.Parts {
		stored.Parts[i] = NewPart{Title: m.storable(part.Title), Issue: m.storable(part.Issue), DependsOn: part.DependsOn}
	}
	return &stored
}

// finish stores how the run ended. While the store is away it tries again as long as the lease lasts;
// after that the store itself gives the run up. A process that is stopping tries once.
func (m *Manager) finish(run *running, held *lease, journal *journal, ending Ending, log *slog.Logger) {
	// The error is only stored: it can repeat what the issue, the model or a command said.
	log.Info("run ended", "state", ending.State, "failure_code", ending.FailureCode, "waits_for", ending.WaitFor, "ci", ending.CI, "pull_request", ending.PullRequestURL)
	for {
		journal.flush(context.WithoutCancel(m.ctx))
		ctx, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), storeTimeout)
		err := m.store.Finish(ctx, held.runID, ending)
		cancel()
		if err == nil {
			return
		}
		log.Warn("store the end of the run", "error", m.storable(err.Error()))
		if errors.Is(err, ErrLeaseLost) || m.ctx.Err() != nil || held.ended() {
			return
		}
		run.alive(stuckGrace)
		select {
		case <-m.ctx.Done():
		case <-time.After(finishRetry):
		}
	}
}

// journal is the Journal of one run.
type journal struct {
	store  Store
	runID  string
	lease  *lease
	log    *slog.Logger
	redact func(string) string

	mu sync.Mutex
	// steps and tokens were used but are not stored yet.
	steps, tokens int
}

func (j *journal) SaveBase(ctx context.Context, base gitrepo.Base) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return j.stored(j.store.SaveBase(ctx, j.runID, base))
}

func (j *journal) SavePublication(ctx context.Context, publication Publication) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	return j.stored(j.store.SavePublication(ctx, j.runID, publication))
}

func (j *journal) Confirm(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return j.stored(j.lease.renew(ctx))
}

// stored marks a store that does not answer as an outage.
func (j *journal) stored(err error) error {
	if err == nil || errors.Is(err, ErrLeaseLost) || errors.Is(err, ErrCanceled) {
		return err
	}
	return fault.Mark(fmt.Errorf("the database: %w", err), fault.Temporary)
}

func (j *journal) MergingStopped(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	stopped, err := j.store.MergingStopped(ctx)
	return stopped, j.stored(err)
}

func (j *journal) LockMerging(ctx context.Context) (Lock, error) {
	held, err := j.store.Lock(ctx, LockMerging)
	if err != nil && ctx.Err() == nil {
		return nil, j.stored(err)
	}
	return held, err
}

// TakeSlot waits. A store that does not answer is asked again: the run has its agent's work to lose.
func (j *journal) TakeSlot(ctx context.Context) (func(), error) {
	slot := newID()
	for {
		asked, cancel := context.WithTimeout(ctx, storeTimeout)
		taken, err := j.store.TakeSlot(asked, j.runID, slot)
		cancel()
		switch {
		case err == nil && taken:
			return sync.OnceFunc(func() { j.freeSlot(context.WithoutCancel(ctx), slot) }), nil
		case errors.Is(err, ErrLeaseLost):
			return nil, err
		case err != nil && ctx.Err() == nil:
			j.log.Warn("ask for a workspace", "error", j.redact(err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(slotPoll):
		}
	}
}

// freeSlot gives a slot back. While the store is away it goes on trying beside the run, for as long as
// the run is in charge: the slot of a run that is over is free anyway.
func (j *journal) freeSlot(ctx context.Context, slot string) {
	free := func() error {
		asked, cancel := context.WithTimeout(ctx, storeTimeout)
		defer cancel()
		return j.store.FreeSlot(asked, slot)
	}
	if free() == nil {
		return
	}
	go func() {
		for tries := 1; !j.lease.ended(); tries++ {
			time.Sleep(slotPoll)
			err := free()
			if err == nil {
				return
			}
			if tries == freeTries {
				j.log.Warn("give a workspace back", "error", j.redact(err.Error()))
			}
		}
	}()
}

func (j *journal) Used(steps, tokens int) {
	j.mu.Lock()
	j.steps, j.tokens = j.steps+steps, j.tokens+tokens
	j.mu.Unlock()
	j.flush(context.Background())
}

// flush stores what was used. What cannot be stored is kept for the next time.
func (j *journal) flush(ctx context.Context) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.steps == 0 && j.tokens == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if err := j.store.AddUsage(ctx, j.runID, j.steps, j.tokens); err != nil {
		j.log.Warn("store what was used", "error", j.redact(err.Error()))
		return
	}
	j.steps, j.tokens = 0, 0
}

// PlaceOpened does not fail: a workplace that is not recorded goes at its time limit.
func (j *journal) PlaceOpened(ctx context.Context, place workplace.Workplace) {
	j.record(ctx, "record a workplace", func(ctx context.Context) error { return j.store.AddPlace(ctx, j.runID, place) })
}

func (j *journal) PlaceClosed(ctx context.Context, place workplace.Workplace) {
	j.record(ctx, "record that a workplace is gone", func(ctx context.Context) error {
		return j.store.RemovePlace(ctx, j.runID, place)
	})
}

func (j *journal) record(ctx context.Context, what string, do func(context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := do(ctx); err != nil {
		j.log.Warn(what, "error", j.redact(err.Error()))
	}
}
