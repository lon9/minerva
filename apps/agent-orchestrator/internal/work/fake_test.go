package work

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

var errAway = errors.New("the store is away")

// fakeStore holds a queue and what it is told. workdb tests the rules of the real one.
type fakeStore struct {
	mu sync.Mutex
	// away has every method fail, and lost and canceled what Renew says.
	away, lost, canceled bool
	issues               []string
	added                []Submission
	endings              []Ending
	renewals             int
	steps, tokens        int
	leftovers            []Leftover
	// claimed counts the runs that were given out, running those that have not finished. atOnce is how
	// many may be in progress, 1 if it is 0.
	claimed, running, atOnce int
	// crashed are the leftovers of a run whose lease will be found to have run out.
	crashed []Leftover
	base    gitrepo.Base
	// fired counts the calls of Fire, and answers are what Answer was given.
	fired    int
	answers  []string
	watched  []Watched
	verdicts map[string]Verdict
	// unmerged is what Unmerged returns until it is settled, and settled what SettleMerge was told.
	unmerged []Work
	settled  map[string]bool
	// due is what DueNotices returns, and sent the thread of each notice by its ID.
	due    []Notice
	sent   map[string]int
	thread int
	// notNew are the issues that NewIssues leaves out, and addErr what Add returns.
	notNew []int
	addErr error
	// deliveries are handed out once each, and delivered has the comment of each by its ID.
	deliveries []Delivery
	delivered  map[string]int64
	open       []OpenQuestion
	// heard are the works whose questions had no reply.
	heard []string
	// schedules are what DueSchedules was given, dueNow what it returns, and skipped the names that SkipSchedule was given.
	schedules []repoconfig.Schedule
	dueNow    []Due
	triage    bool
	skipped   []string
	// reviewed is what Reviewed returns, and revised what Revise was given, with reviseErr as its answer.
	reviewed  []Reviewed
	revised   []Revision
	reviewIDs [][]int64
	reviseErr error
	// follows says that another process leads. renewDelay is how long Renew takes. slotsTaken of the one
	// slot are taken by others, slotAsks counts the tries, and freed the slots given back.
	follows                     bool
	renewDelay                  time.Duration
	slotsTaken, slotAsks, freed int
	// freeFails is how many calls of FreeSlot fail.
	freeFails int
}

func (s *fakeStore) Lead(context.Context) (leading bool, err error) {
	err = s.use(func() { leading = !s.follows })
	return leading, err
}

func (s *fakeStore) TakeSlot(context.Context, string, string) (taken bool, err error) {
	err = s.use(func() {
		s.slotAsks++
		taken = s.slotsTaken == 0
	})
	return taken, err
}

func (s *fakeStore) FreeSlot(context.Context, string) (err error) {
	if away := s.use(func() {
		if s.freeFails > 0 {
			s.freeFails--
			err = errAway
			return
		}
		s.freed++
	}); away != nil {
		return away
	}
	return err
}

func (s *fakeStore) Lock(context.Context, LockName) (Lock, error) {
	return nil, errors.New("not faked")
}

func (s *fakeStore) firings() (fired int) {
	s.set(func() { fired = s.fired })
	return fired
}

func (s *fakeStore) asked() (asks int) {
	s.set(func() { asks = s.slotAsks })
	return asks
}

func (s *fakeStore) freedSlots() (freed int) {
	s.set(func() { freed = s.freed })
	return freed
}

func (s *fakeStore) Reviewed(context.Context) (reviewed []Reviewed, err error) {
	err = s.use(func() { reviewed = s.reviewed })
	return reviewed, err
}

func (s *fakeStore) Revise(_ context.Context, _ string, reviews []int64, revision Revision) error {
	if err := s.use(func() { s.revised, s.reviewIDs = append(s.revised, revision), append(s.reviewIDs, reviews) }); err != nil {
		return err
	}
	return s.reviseErr
}

func (s *fakeStore) DueSchedules(_ context.Context, schedules []repoconfig.Schedule) (due []Due, err error) {
	err = s.use(func() { s.schedules, due = schedules, s.dueNow })
	return due, err
}

func (s *fakeStore) SkipSchedule(_ context.Context, name string, _ time.Time) error {
	return s.use(func() { s.skipped = append(s.skipped, name) })
}

func (s *fakeStore) Heard(_ context.Context, question OpenQuestion) error {
	return s.use(func() { s.heard = append(s.heard, question.WorkID) })
}

func (s *fakeStore) NextDelivery(context.Context) (due Delivery, found bool, err error) {
	err = s.use(func() {
		if found = len(s.deliveries) > 0; found {
			due, s.deliveries = s.deliveries[0], s.deliveries[1:]
		}
	})
	return due, found, err
}

func (s *fakeStore) Delivered(_ context.Context, id string, comment int64) error {
	return s.use(func() {
		if s.delivered == nil {
			s.delivered = map[string]int64{}
		}
		s.delivered[id] = comment
	})
}

func (s *fakeStore) OpenQuestions(context.Context) (open []OpenQuestion, err error) {
	err = s.use(func() { open = s.open })
	return open, err
}

func (s *fakeStore) use(do func()) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.away {
		return errAway
	}
	do()
	return nil
}

func (s *fakeStore) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *fakeStore) MergingStopped(context.Context) (bool, error) { return false, s.use(func() {}) }

func (s *fakeStore) Migrate(context.Context) error { return s.use(func() {}) }

func (s *fakeStore) NewIssues(_ context.Context, issues []codehost.Issue) (fresh []codehost.Issue, err error) {
	err = s.use(func() {
		for _, issue := range issues {
			if !slices.Contains(s.notNew, issue.Number) {
				fresh = append(fresh, issue)
			}
		}
	})
	return fresh, err
}

func (s *fakeStore) Add(_ context.Context, id string, submission Submission) (Work, error) {
	if s.addErr != nil {
		return Work{}, s.addErr
	}
	return Work{ID: id, State: StateQueued}, s.use(func() {
		s.added = append(s.added, submission)
		s.issues = append(s.issues, submission.Issue)
	})
}

func (s *fakeStore) Get(_ context.Context, id string) (Work, error) {
	return Work{ID: id}, s.use(func() {})
}
func (s *fakeStore) List(context.Context) ([]Work, error) { return nil, s.use(func() {}) }
func (s *fakeStore) Cancel(_ context.Context, id, _ string) (Work, error) {
	return Work{ID: id, State: StateRunning}, s.use(func() {})
}
func (s *fakeStore) Answer(_ context.Context, id string, number int, answer, by string) (Work, error) {
	return Work{ID: id}, s.use(func() {
		s.answers = append(s.answers, fmt.Sprint(id, "|", number, "|", answer, "|", by))
		s.issues = append(s.issues, "answered")
	})
}
func (s *fakeStore) Unmerged(context.Context) (works []Work, err error) {
	err = s.use(func() { works = s.unmerged })
	return works, err
}
func (s *fakeStore) Watched(context.Context) (watched []Watched, err error) {
	err = s.use(func() { watched = s.watched })
	return watched, err
}
func (s *fakeStore) SettleWatch(_ context.Context, id string, verdict Verdict) error {
	return s.use(func() {
		if s.verdicts == nil {
			s.verdicts = map[string]Verdict{}
		}
		s.verdicts[id] = verdict
	})
}
func (s *fakeStore) SettleMerge(_ context.Context, id string, merged bool, _ string) error {
	return s.use(func() {
		if s.settled == nil {
			s.settled = map[string]bool{}
		}
		s.settled[id] = merged
	})
}
func (s *fakeStore) DueNotices(context.Context) (due []Notice, err error) {
	err = s.use(func() { due = s.due })
	return due, err
}
func (s *fakeStore) NoticeTried(_ context.Context, id string, thread int, sent bool) error {
	return s.use(func() {
		s.thread = thread
		if !sent {
			return
		}
		if s.sent == nil {
			s.sent = map[string]int{}
		}
		s.sent[id] = thread
	})
}

func (s *fakeStore) isSent(id string, thread int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	got, ok := s.sent[id]
	return ok && got == thread
}

func (s *fakeStore) Fire(context.Context) error { return s.use(func() { s.fired++ }) }
func (s *fakeStore) Unended(context.Context) ([]string, error) {
	return []string{"w1"}, s.use(func() {})
}
func (s *fakeStore) Pause(context.Context, string, string) error { return s.use(func() {}) }
func (s *fakeStore) Resume(context.Context, string) error        { return s.use(func() {}) }
func (s *fakeStore) SetTriage(_ context.Context, on bool) error {
	return s.use(func() { s.triage = on })
}
func (s *fakeStore) Status(context.Context) (Status, error) { return Status{}, s.use(func() {}) }
func (s *fakeStore) Expire(context.Context) (expired bool, err error) {
	err = s.use(func() {
		if s.crashed != nil {
			expired, s.leftovers, s.crashed = true, s.crashed, nil
		}
	})
	return expired, err
}
func (s *fakeStore) Prune(context.Context, time.Duration) error { return s.use(func() {}) }

func (s *fakeStore) Leftovers(context.Context) (left []Leftover, err error) {
	err = s.use(func() { left = s.leftovers })
	return left, err
}

func (s *fakeStore) Claim(_ context.Context, runID string, _ time.Duration) (claim Claim, found bool, err error) {
	err = s.use(func() {
		if len(s.issues) > 0 && s.running < max(s.atOnce, 1) {
			s.claimed++
			s.running++
			claim, found = Claim{RunID: runID, Work: Work{ID: fmt.Sprintf("w%d", s.claimed), Issue: s.issues[0], Attempts: 1}}, true
			s.issues = s.issues[1:]
		}
	})
	return claim, found, err
}

func (s *fakeStore) Renew(ctx context.Context, _ string, _ time.Duration) (err error) {
	var delay time.Duration
	s.set(func() { delay = s.renewDelay })
	select {
	case <-time.After(delay):
	case <-ctx.Done():
		return ctx.Err()
	}
	if away := s.use(func() {
		s.renewals++
		switch {
		case s.lost:
			err = ErrLeaseLost
		case s.canceled:
			err = ErrCanceled
		}
	}); away != nil {
		return away
	}
	return err
}

func (s *fakeStore) SaveBase(_ context.Context, _ string, base gitrepo.Base) error {
	return s.use(func() { s.base = base })
}
func (s *fakeStore) SavePublication(context.Context, string, Publication) error {
	return s.use(func() {})
}
func (s *fakeStore) AddUsage(_ context.Context, _ string, steps, tokens int) error {
	return s.use(func() { s.steps, s.tokens = s.steps+steps, s.tokens+tokens })
}
func (s *fakeStore) AddPlace(_ context.Context, runID string, place workplace.Workplace) error {
	return s.use(func() { s.leftovers = append(s.leftovers, Leftover{runID, place}) })
}
func (s *fakeStore) RemovePlace(context.Context, string, workplace.Workplace) error {
	return s.use(func() { s.leftovers = nil })
}
func (s *fakeStore) Finish(_ context.Context, _ string, ending Ending) error {
	return s.use(func() {
		s.endings = append(s.endings, ending)
		s.running--
	})
}

// rounds is how often the worker has looked for something to do.
func (s *fakeStore) rounds() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fired
}

func (s *fakeStore) ended() []Ending {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Ending(nil), s.endings...)
}

// runner is a Runner made of functions.
type runner struct {
	triage  bool
	run     func(ctx context.Context, claim Claim, journal Journal) (string, error)
	cleanUp func(left Leftover) error
	// question is what every run that does not fail asks.
	question  *Question
	forget    func(unended []string)
	merge     func(w Work) (Merge, error)
	merged    bool
	notify    func(notice codehost.Notice) (int, error)
	issues    func() ([]codehost.Issue, error)
	issue     func(number int) (codehost.Issue, error)
	schedules func() ([]repoconfig.Schedule, error)
	reviews   func(w Work, seen []int64) (codehost.Reviews, error)
	comment   func(comment codehost.Comment) (int64, error)
	replies   func(issue int, after int64) ([]codehost.Reply, error)
	after     func(merged Watched) (Verdict, error)
}

func (r runner) Comment(_ context.Context, comment codehost.Comment) (int64, error) {
	return r.comment(comment)
}

func (r runner) Replies(_ context.Context, issue int, after int64) ([]codehost.Reply, error) {
	return r.replies(issue, after)
}

func (r runner) Issues(context.Context) ([]codehost.Issue, error) {
	if r.issues != nil {
		return r.issues()
	}
	return nil, nil
}

func (r runner) Settings(ctx context.Context) (Settings, error) {
	schedules, err := r.readSchedules(ctx)
	return Settings{Schedules: schedules, Triage: r.triage}, err
}

func (r runner) readSchedules(context.Context) ([]repoconfig.Schedule, error) {
	if r.schedules != nil {
		return r.schedules()
	}
	return nil, nil
}

func (r runner) Reviews(_ context.Context, w Work, seen []int64) (codehost.Reviews, error) {
	return r.reviews(w, seen)
}

func (r runner) Issue(_ context.Context, number int) (codehost.Issue, error) { return r.issue(number) }

func (r runner) Run(ctx context.Context, claim Claim, journal Journal) (Result, error) {
	url, err := r.run(ctx, claim, journal)
	return Result{PullRequestURL: url, Question: r.question, Merged: r.merged}, err
}

func (r runner) Merge(_ context.Context, w Work) (Merge, string, error) {
	if r.merge != nil {
		merge, err := r.merge(w)
		return merge, "", err
	}
	return MergeOpen, "", nil
}

func (r runner) AfterMerge(_ context.Context, merged Watched) (Verdict, error) {
	if r.after != nil {
		return r.after(merged)
	}
	return Verdict{}, nil
}

func (r runner) Notify(_ context.Context, notice codehost.Notice) (int, error) {
	if r.notify != nil {
		return r.notify(notice)
	}
	return 0, nil
}

func (r runner) Forget(list func() ([]string, error)) error {
	unended, err := list()
	if err != nil {
		return err
	}
	if r.forget != nil {
		r.forget(unended)
	}
	return nil
}

func (r runner) CleanUp(_ context.Context, left Leftover) error { return r.cleanUp(left) }

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !condition(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}
