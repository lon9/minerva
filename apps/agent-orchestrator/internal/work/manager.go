package work

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultTimeout   = time.Hour
	defaultLease     = 5 * time.Minute
	defaultPoll      = 5 * time.Second
	defaultRetention = 90 * 24 * time.Hour

	// storeTimeout bounds one use of the store.
	storeTimeout = 5 * time.Second
	// migrateTimeout bounds one try to update the store's schema.
	migrateTimeout = time.Minute
	// housekeepingInterval is how often old work, and what is kept for ended work, is deleted.
	housekeepingInterval = time.Hour
	// cleanUpInterval is how often leftovers that could not be removed are tried again.
	cleanUpInterval = time.Minute
	// followInterval is how often the pull requests of ended work are looked at, if other work waits for
	// them, and followTimeout bounds one look.
	followInterval = 2 * time.Minute
	followTimeout  = 15 * time.Second
	// cleanUpTimeout bounds the removal of one leftover.
	cleanUpTimeout = time.Minute
	// stuckGrace is how long after its time limit a run may take to end. It is more than the runner
	// needs to clean up.
	stuckGrace = 5 * time.Minute
	// idleGrace is how long the worker may take between two runs before it counts as stuck.
	idleGrace = 5 * time.Minute
)

// Options tunes a Manager. Zero values take the defaults.
type Options struct {
	// Timeout bounds one run.
	Timeout time.Duration
	// Lease is how long after its last sign of life a run is given up.
	Lease time.Duration
	// Poll is how often the store is asked for work.
	Poll      time.Duration
	Retention time.Duration
	// MaxRuns is how many runs this process has at once, those that clean up included. 0 leaves it to the
	// store, which counts those of all processes.
	MaxRuns int
	// Redact cleans a text before it is stored or logged.
	Redact func(string) string
	// FailureCode names the reason of a failure for the statistics.
	FailureCode func(error) string
}

// Manager takes work in and does it. The store says how many runs there are at once.
type Manager struct {
	store   Store
	runner  Runner
	options Options

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	// wake tells the worker that there may be work.
	wake  chan struct{}
	ready atomic.Bool
	// aliveUntil, in Unix nanoseconds, is when the worker counts as stuck.
	aliveUntil atomic.Int64
	// working counts the runs in progress.
	working sync.WaitGroup
	// claiming is held from taking a run from the store until it is in runs, so that Cancel finds it.
	claiming sync.Mutex

	// leading is whether this process led at the last look. Only the worker uses it.
	leading bool
	// rewritten are the marks that the log has told about. Only the worker uses it.
	rewritten map[string]bool
	// hearFrom is which open question is looked at first. Only the worker uses it.
	hearFrom int

	mu sync.Mutex
	// runs are those in progress, by their ID.
	runs map[string]*running
}

// running is a run in progress.
type running struct {
	work string
	stop context.CancelCauseFunc
	// lease is the run's. It is nil in no run that was started.
	lease *lease
	// aliveUntil, in Unix nanoseconds, is when the run counts as stuck.
	aliveUntil atomic.Int64
}

func (r *running) alive(grace time.Duration) { r.aliveUntil.Store(time.Now().Add(grace).UnixNano()) }

// NewManager returns a Manager and starts its worker. Call Shutdown before the process exits.
func NewManager(store Store, runner Runner, options Options) *Manager {
	if options.Timeout <= 0 {
		options.Timeout = defaultTimeout
	}
	if options.Lease <= 0 {
		options.Lease = defaultLease
	}
	if options.Poll <= 0 {
		options.Poll = defaultPoll
	}
	if options.Retention <= 0 {
		options.Retention = defaultRetention
	}
	if options.Redact == nil {
		options.Redact = func(s string) string { return s }
	}
	if options.FailureCode == nil {
		options.FailureCode = func(error) string { return FailureOther }
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		store: store, runner: runner, options: options, ctx: ctx, cancel: cancel,
		done: make(chan struct{}), wake: make(chan struct{}, 1), runs: map[string]*running{},
	}
	m.alive(idleGrace)
	go m.serve()
	return m
}

// Shutdown ends the runs in progress, waits for them to clean up and leaves their work to the next
// process.
func (m *Manager) Shutdown() {
	m.cancel()
	<-m.done
}

// Healthy says whether the worker and every run are moving. A store or a service that is away does not
// make it unhealthy: a restart would not help.
func (m *Manager) Healthy() bool {
	now := time.Now().UnixNano()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.runs {
		if now >= run.aliveUntil.Load() {
			return false
		}
	}
	return now < m.aliveUntil.Load()
}

func (m *Manager) alive(grace time.Duration) {
	m.aliveUntil.Store(time.Now().Add(grace).UnixNano())
}

// Submit takes an issue in.
func (m *Manager) Submit(ctx context.Context, submission Submission) (Work, error) {
	if !m.ready.Load() {
		return Work{}, ErrUnavailable
	}
	dependsOn := make([]string, len(submission.DependsOn))
	for i, id := range submission.DependsOn {
		dependsOn[i] = m.storable(id)
	}
	return m.accept(ctx, newID(), Submission{
		Issue: submission.Issue, Key: m.storable(submission.Key), By: submission.By,
		Priority: submission.Priority, DependsOn: dependsOn,
	})
}

// accept stores new work.
func (m *Manager) accept(ctx context.Context, id string, submission Submission) (Work, error) {
	submission.Issue, submission.By = m.storable(submission.Issue), m.storable(submission.By)
	added, err := m.store.Add(ctx, id, submission)
	if err != nil {
		return Work{}, err
	}
	slog.Info("work accepted", "work", added.ID)
	m.wakeUp()
	return added, nil
}

// Answer answers the question that the work waits for, and has the work go on.
func (m *Manager) Answer(ctx context.Context, id string, number int, answer, by string) (Work, error) {
	if !m.ready.Load() {
		return Work{}, ErrUnavailable
	}
	answered, err := m.store.Answer(ctx, id, number, m.storable(answer), m.storable(by))
	if err != nil {
		return Work{}, err
	}
	slog.Info("question answered", "work", id, "question", number)
	m.wakeUp()
	return answered, nil
}

// wakeUp has the worker look for work now.
func (m *Manager) wakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Get returns one piece of work.
func (m *Manager) Get(ctx context.Context, id string) (Work, error) {
	if !m.ready.Load() {
		return Work{}, ErrUnavailable
	}
	return m.store.Get(ctx, id)
}

// List returns the newest work.
func (m *Manager) List(ctx context.Context) ([]Work, error) {
	if !m.ready.Load() {
		return nil, ErrUnavailable
	}
	return m.store.List(ctx)
}

// Cancel ends the work, and its run if there is one.
func (m *Manager) Cancel(ctx context.Context, id, by string) (Work, error) {
	if !m.ready.Load() {
		return Work{}, ErrUnavailable
	}
	canceled, err := m.store.Cancel(ctx, id, m.storable(by))
	if err != nil {
		return Work{}, err
	}
	slog.Info("work canceled", "work", id)
	// A run of the work that is being taken just now is waited for.
	m.claiming.Lock()
	defer m.claiming.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	// The run would learn it with the next renewal of its lease.
	for _, run := range m.runs {
		if run.work == id {
			run.stop(ErrCanceled)
		}
	}
	return canceled, nil
}

// Pause keeps new work from starting. Work that was begun goes on.
func (m *Manager) Pause(ctx context.Context, by string) error {
	if !m.ready.Load() {
		return ErrUnavailable
	}
	return m.store.Pause(ctx, "paused by a person", m.storable(by))
}

// Resume undoes Pause, and what stopped the work after failures.
func (m *Manager) Resume(ctx context.Context, by string) error {
	if !m.ready.Load() {
		return ErrUnavailable
	}
	return m.store.Resume(ctx, m.storable(by))
}

// Status summarizes the work.
func (m *Manager) Status(ctx context.Context) (Status, error) {
	if !m.ready.Load() {
		return Status{}, ErrUnavailable
	}
	return m.store.Status(ctx)
}

// serve is the worker. It does what is to be done between the runs, also while there are some, and
// starts them.
func (m *Manager) serve() {
	defer close(m.done)
	defer m.working.Wait()
	var last tended
	for m.ctx.Err() == nil {
		m.alive(idleGrace)
		if !m.ready.Load() {
			if err := m.within(migrateTimeout, m.store.Migrate); err != nil {
				slog.Warn("the database is not ready", "error", m.storable(err.Error()))
				m.pause()
				continue
			}
			m.ready.Store(true)
			slog.Info("the database is ready")
		}
		if m.leads() {
			m.tend(&last)
		}
		if !m.startRun() {
			m.pause()
		}
	}
}

// leads says whether this process does what is done between the runs: of several, only one does.
func (m *Manager) leads() (leading bool) {
	m.warn("look which process leads", m.within(storeTimeout, func(ctx context.Context) (err error) {
		leading, err = m.store.Lead(ctx)
		return err
	}))
	if leading != m.leading {
		m.leading = leading
		slog.Info("the lead changed", "leading", leading)
	}
	return leading
}

// tended is when each thing that is done between the runs was done last, or is due next.
type tended struct {
	pruned, cleaned, followed, notify, intake, scheduled, heard, reviewed, watched time.Time
}

// tend does what is due between the runs.
func (m *Manager) tend(last *tended) {
	if time.Since(last.pruned) >= housekeepingInterval {
		last.pruned = time.Now()
		m.warn("delete old work", m.within(storeTimeout, func(ctx context.Context) error {
			return m.store.Prune(ctx, m.options.Retention)
		}))
		m.warn("remove what was kept for ended work", m.forget())
	}
	m.warn("fire the timers", m.within(storeTimeout, m.store.Fire))
	var expired bool
	m.warn("look for runs that stopped", m.within(storeTimeout, func(ctx context.Context) (err error) {
		expired, err = m.store.Expire(ctx)
		return err
	}))
	if expired || time.Since(last.cleaned) >= cleanUpInterval {
		last.cleaned = time.Now()
		m.cleanUp()
	}
	if time.Since(last.followed) >= followInterval {
		last.followed = time.Now()
		m.follow()
	}
	if !time.Now().Before(last.notify) {
		last.notify = time.Now().Add(m.notify())
	}
	if !time.Now().Before(last.intake) {
		last.intake = time.Now().Add(m.intake())
	}
	if !time.Now().Before(last.scheduled) {
		last.scheduled = time.Now().Add(m.schedule())
	}
	if time.Since(last.heard) >= repliesInterval {
		last.heard = time.Now()
		m.hear()
	}
	if time.Since(last.reviewed) >= reviewInterval {
		last.reviewed = time.Now()
		m.review()
	}
	if time.Since(last.watched) >= reviewInterval {
		last.watched = time.Now()
		m.watch()
	}
	m.deliver()
}

func (m *Manager) inProgress(runID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.runs[runID]
	return ok
}

func (m *Manager) anyLeaseEnded() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, run := range m.runs {
		if run.lease.ended() {
			return true
		}
	}
	return false
}

// full says whether this process has as many runs as it may.
func (m *Manager) full() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.options.MaxRuns > 0 && len(m.runs) >= m.options.MaxRuns
}

// startRun starts a run of the next work, if the store gives one out.
func (m *Manager) startRun() bool {
	m.claiming.Lock()
	defer m.claiming.Unlock()
	// The store may give out the work of a run that lost its lease again, while that run still cleans up here.
	if m.anyLeaseEnded() || m.full() {
		return false
	}
	var claim Claim
	var found bool
	asked := time.Now()
	m.warn("look for work", m.within(storeTimeout, func(ctx context.Context) (err error) {
		claim, found, err = m.store.Claim(ctx, newID(), m.options.Lease)
		return err
	}))
	if !found {
		return false
	}
	ctx, stop := context.WithCancelCause(m.ctx)
	run := &running{work: claim.Work.ID, stop: stop,
		lease: &lease{store: m.store, runID: claim.RunID, duration: m.options.Lease, until: asked.Add(m.options.Lease)}}
	run.alive(m.options.Timeout + stuckGrace)
	m.mu.Lock()
	m.runs[claim.RunID] = run
	m.mu.Unlock()
	m.working.Go(func() {
		defer func() {
			stop(nil)
			m.mu.Lock()
			delete(m.runs, claim.RunID)
			m.mu.Unlock()
			// There is room for another one.
			m.wakeUp()
		}()
		m.execute(ctx, run, claim)
	})
	return true
}

// pause waits for the next look at the store.
func (m *Manager) pause() {
	select {
	case <-m.ctx.Done():
	case <-m.wake:
	case <-time.After(m.options.Poll):
	}
}

func (m *Manager) within(limit time.Duration, use func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(m.ctx, limit)
	defer cancel()
	return use(ctx)
}

func (m *Manager) warn(what string, err error) {
	if err != nil && m.ctx.Err() == nil {
		slog.Warn(what, "error", m.storable(err.Error()))
	}
}

// cleanUp removes what runs that stopped have left on the platform. It takes up room that the next
// run may need.
func (m *Manager) cleanUp() {
	var leftovers []Leftover
	m.warn("look for what runs left", m.within(storeTimeout, func(ctx context.Context) (err error) {
		leftovers, err = m.store.Leftovers(ctx)
		return err
	}))
	for _, left := range leftovers {
		// A run in progress removes its own, also if the store has given it up.
		if m.inProgress(left.RunID) {
			continue
		}
		m.alive(idleGrace)
		err := m.within(cleanUpTimeout, func(ctx context.Context) error { return m.runner.CleanUp(ctx, left) })
		if err == nil {
			err = m.within(storeTimeout, func(ctx context.Context) error {
				return m.store.RemovePlace(ctx, left.RunID, left.Place)
			})
		}
		m.warn("remove what a run left", err)
	}
}

// follow looks whether the work that other work waits for was merged, if no run looks itself. After an error the rest waits
// for the next time: the hosting service is likely away for all of it.
func (m *Manager) follow() {
	var unmerged []Work
	m.warn("look for work that others wait for", m.within(storeTimeout, func(ctx context.Context) (err error) {
		unmerged, err = m.store.Unmerged(ctx)
		return err
	}))
	for _, w := range unmerged {
		m.alive(idleGrace)
		var merge Merge
		var head string
		err := m.within(followTimeout, func(ctx context.Context) (err error) {
			merge, head, err = m.runner.Merge(ctx, w)
			return err
		})
		if err == nil && merge != MergeOpen {
			err = m.within(storeTimeout, func(ctx context.Context) error {
				return m.store.SettleMerge(ctx, w.ID, merge == MergeDone, head)
			})
		}
		if err != nil {
			m.warn("look whether work was merged", err)
			return
		}
		if merge != MergeOpen {
			slog.Info("work that others wait for is settled", "work", w.ID, "merged", merge == MergeDone)
		}
	}
}

// forget removes what is kept for work that has ended. Work can end without a run.
func (m *Manager) forget() error {
	return m.within(storeTimeout, func(ctx context.Context) error {
		return m.runner.Forget(func() ([]string, error) { return m.store.Unended(ctx) })
	})
}

// storable is a text as the store takes it: without secrets, and without what Postgres refuses.
func (m *Manager) storable(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(m.options.Redact(text), "\uFFFD"), "\x00", "")
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // never fails since Go 1.24
	return hex.EncodeToString(b)
}
