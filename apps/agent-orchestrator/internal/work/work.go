// Package work takes issues in, keeps what becomes of them in a Store, and works on them one at a
// time. A piece of work outlives the process: a run that a crash ended is taken up again.
package work

import (
	"context"
	"errors"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
)

// State is where a piece of work is.
type State string

const (
	// StateQueued waits for its turn.
	StateQueued State = "queued"
	// StateRunning has a run in progress.
	StateRunning State = "running"
	// StateWaiting waits for something outside, and uses nothing meanwhile.
	StateWaiting   State = "waiting"
	StateSucceeded State = "succeeded"
	StateFailed    State = "failed"
	StateCanceled  State = "canceled"
)

var (
	// ErrFull means that too much work is queued already.
	ErrFull = errors.New("too much work is queued")
	// ErrNotFound means that there is no such work.
	ErrNotFound = errors.New("no such work")
	// ErrEnded means that the work cannot be canceled any more.
	ErrEnded = errors.New("the work has ended")
	// ErrNoQuestion means that the work is not waiting for an answer to that question.
	ErrNoQuestion = errors.New("the work is not waiting for an answer to this question")
	// ErrNoDependency means that work was to depend on work that does not exist.
	ErrNoDependency = errors.New("the work it depends on does not exist")
	// ErrTaken means that work was begun for the mark on the issue already, or is open for the issue.
	ErrTaken = errors.New("there is work for the issue already")
	// ErrUnavailable means that the store cannot be used, so nothing is accepted.
	ErrUnavailable = errors.New("the database cannot be used now")

	// ErrLeaseLost means that the run is not, or may not be, the one in charge of the work any more.
	ErrLeaseLost = errors.New("the run lost its lease")
	// ErrCanceled means that a person canceled the work.
	ErrCanceled = errors.New("the work was canceled")
	// ErrDailyLimit means that the work could use more tokens than are left for today.
	ErrDailyLimit = errors.New("not enough tokens are left for today")
	// ErrTokensReserved means that runs in progress may use tokens that the work needs. What they leave
	// is for it later.
	ErrTokensReserved = errors.New("the tokens that are left for today may be used by runs in progress")
	// ErrTookTooLong means that a run did not end within its time limit.
	ErrTookTooLong = errors.New("the run took too long")
	// ErrPullRequestClosed means that a person closed the pull request without merging it, which
	// ends the work.
	ErrPullRequestClosed = errors.New("the pull request was closed")
)

// WaitingFor is what waiting work waits for.
type WaitingFor string

const (
	// WaitingForService is a service that is away. The work is tried again by itself.
	WaitingForService WaitingFor = "external"
	// WaitingForHuman is the answer to a question.
	WaitingForHuman WaitingFor = "human"
	// WaitingForCI is the hosting service's CI, on the commit that was pushed last.
	WaitingForCI WaitingFor = "ci"
	// WaitingForDependency is the merge of other work.
	WaitingForDependency WaitingFor = "dependency"
	// WaitingForChildren is the parts that the task was split into.
	WaitingForChildren WaitingFor = "children"
)

// Priority is how urgent a person says that work is. Empty means that nobody said.
type Priority string

const (
	PriorityHigh   Priority = "high"
	PriorityMedium Priority = "medium"
	PriorityLow    Priority = "low"
)

// Valid says whether p is a priority, or none.
func (p Priority) Valid() bool {
	switch p {
	case "", PriorityHigh, PriorityMedium, PriorityLow:
		return true
	}
	return false
}

// Submission is a request for work.
type Submission struct {
	Issue string
	// Key, if not empty, makes a repeated request return the same work.
	Key      string
	By       string
	Priority Priority
	// DependsOn are the ids of the work that has to be merged first.
	DependsOn []string
	// IssueNumber and IssueMark are the issue on the hosting service that the work is for, and the mark that began
	// it. They are zero for work that came in another way.
	IssueNumber int
	IssueMark   string
	// Kind is what the work is for.
	Kind Kind
	// Schedule and ScheduleTime are the name of the schedule that begins the work, and for which time. They are zero
	// for other work.
	Schedule     string
	ScheduleTime time.Time
}

// Dependency is work that has to be merged before other work begins.
type Dependency struct {
	ID     string `json:"id"`
	Merged bool   `json:"merged"`
	// Guessed says that a triage named it, and no person did.
	Guessed bool `json:"guessed,omitempty"`
}

// Merge is what became of a pull request.
type Merge int

const (
	// MergeOpen means that it can still be merged.
	MergeOpen Merge = iota
	MergeDone
	// MergeNever means that it was closed, or that there is none.
	MergeNever
)

// CI is what the hosting service's CI said about the pull request when the work ended.
type CI string

const (
	CIPassed CI = "passed"
	CIFailed CI = "failed"
	// CINone means that nothing ran. That is not a success.
	CINone CI = "none"
	// CINotRun means that something was to run, and did not or was stopped.
	CINotRun CI = "not_run"
	// CIUnreadable means that the token may not read the results.
	CIUnreadable CI = "unreadable"
	CITimedOut   CI = "timed_out"
	// CISuperseded means that somebody else changed the branch, which is theirs from then on.
	CISuperseded CI = "superseded"
)

// MaxQuestions is how many questions one piece of work may ask.
const MaxQuestions = 3

// Question is what a run asks a person. The model wrote Text, Progress and what Commit holds.
type Question struct {
	Text string
	// Progress is what the run found out and did, for the run that goes on after the answer.
	Progress string
	// Commit is what the work has changed so far. Empty means nothing.
	Commit string
}

// Asked is a question as it is stored, with its answer once there is one.
type Asked struct {
	// Number counts the work's questions from 1. An answer names it.
	Number     int       `json:"number"`
	Text       string    `json:"question"`
	AskTime    time.Time `json:"ask_time"`
	Answer     string    `json:"answer,omitempty"`
	AnsweredBy string    `json:"answered_by,omitempty"`
	AnswerTime time.Time `json:"answer_time,omitzero"`
}

// Work is one issue and what became of it.
type Work struct {
	ID    string `json:"id"`
	State State  `json:"state"`
	// WaitingFor is set in StateWaiting only.
	WaitingFor WaitingFor `json:"waiting_for,omitempty"`
	// Issue is left out of lists.
	Issue string `json:"issue,omitempty"`
	// IssueNumber is the issue on the hosting service, if the work came from there.
	IssueNumber int `json:"issue_number,omitempty"`
	// IssueMark is the mark on the issue that began the work.
	IssueMark string `json:"-"`
	// Kind is empty for work that somebody asked for.
	Kind Kind `json:"kind,omitempty"`
	// Schedule is the name of the schedule that began the work, if one did.
	Schedule    string   `json:"schedule,omitempty"`
	RequestedBy string   `json:"requested_by,omitempty"`
	Priority    Priority `json:"priority,omitempty"`
	// DependsOn is in the order of the ids.
	DependsOn []Dependency `json:"depends_on,omitempty"`
	// ModelPriority and PriorityReason are what a triage said.
	ModelPriority  Priority `json:"model_priority,omitempty"`
	PriorityReason string   `json:"priority_reason,omitempty"`
	// Parent is the work that was split, if this is a part of it, and ParentIssue that work's issue. Parts are
	// the work that this one was split into.
	Parent      string `json:"parent,omitempty"`
	ParentIssue int    `json:"-"`
	Parts       []Part `json:"parts,omitempty"`
	// Error is why the work failed, or what it waits for.
	Error          string `json:"error,omitempty"`
	FailureCode    string `json:"failure_code,omitempty"`
	PullRequestURL string `json:"pull_request_url,omitempty"`
	// CI is empty until it is known.
	CI CI `json:"ci,omitempty"`
	// MergeNote says why the pull request was not merged by itself, and AutoMerged that it was. RevertURL is the
	// pull request that takes it back, because CI failed after the merge.
	MergeNote  MergeNote `json:"merge_note,omitempty"`
	AutoMerged bool      `json:"auto_merged,omitempty"`
	RevertURL  string    `json:"revert_pull_request_url,omitempty"`
	// Attempts counts the runs, without those that an update, an outage outside, a question or waiting
	// for CI ended.
	Attempts int `json:"attempts"`
	// Steps and Tokens are the sums over all runs.
	Steps      int       `json:"steps"`
	Tokens     int       `json:"tokens"`
	CreateTime time.Time `json:"create_time"`
	StartTime  time.Time `json:"start_time,omitzero"`
	EndTime    time.Time `json:"end_time,omitzero"`
	// MergeTime is when the pull request was found to be merged. After the work has ended, that is
	// looked at only while other work waits for it.
	MergeTime time.Time `json:"merge_time,omitzero"`
	// NotBefore is when work that waits for a service or for CI is looked at again, or when queued work
	// that was put off may go on.
	NotBefore time.Time `json:"not_before,omitzero"`
	// Deadline is when work that waits for a person fails.
	Deadline time.Time `json:"deadline,omitzero"`
	// Questions are in the order they were asked. They are left out of lists.
	Questions []Asked `json:"questions,omitempty"`
	// Revisions are what people requested in reviews of the pull request, in their order. They are left out of lists.
	Revisions []Revision `json:"revisions,omitempty"`
}

// Publication is what is about to be pushed. It is stored before the push, so that a later run can
// tell its own branch from another and open the same pull request.
type Publication struct {
	Commit string `json:"commit"`
	// Previous is the commit the branch had before, empty if there was no branch. The branch still has
	// it if the run was cut off before the push.
	Previous string `json:"previous,omitempty"`
	// Fixes counts the commits that were added because CI failed.
	Fixes int `json:"fixes,omitempty"`
	// Revision is the number of the last of the work's revisions that Commit answers.
	Revision int `json:"revision,omitempty"`
	// Answered is the number of the last of them that Previous answers. One commit can answer several.
	Answered int `json:"answered,omitempty"`
	// Told says that the pull request is there and describes Commit. The store sets it when the work
	// begins to wait for CI.
	Told bool `json:"told,omitempty"`
	// Hold is why Commit may not be merged by itself, as far as that was known when it was made.
	Hold MergeNote `json:"hold,omitempty"`
	// Generated are the files of Commit that the repository's generator made again. They do not count
	// toward what may be merged.
	Generated []string `json:"generated,omitempty"`
	// Readied says that the application has made the pull request no draft, and Merging that it is about to
	// merge it.
	Readied bool `json:"readied,omitempty"`
	// Lifted says that the draft was in fact lifted: a draft after that was made by a person.
	Lifted      bool                 `json:"lifted,omitempty"`
	Merging     bool                 `json:"merging,omitempty"`
	PullRequest codehost.PullRequest `json:"pull_request"`
}

// Claim is work that a run has taken on.
type Claim struct {
	Work  Work
	RunID string
	// Base is the commit the first run started from, zero before that. Every later run keeps it.
	Base        gitrepo.Base
	Publication *Publication
	// Published is how long the work has waited for the CI of Publication.
	Published time.Duration
	// Kept and Progress are the Commit and Progress of the last question. Storing a Publication replaces
	// them with its commit and nothing: Kept never lacks what was published.
	Kept     string
	Progress string
	// StepsBefore and TokensBefore are what the work had used when the last revision was requested. The limits of the
	// work count from there.
	StepsBefore, TokensBefore int
	// TokensLeftToday is how many tokens all work together may still use today. It is negative if more
	// was used than the limit.
	TokensLeftToday int
	// TokensReserved is how much of that day's rest the other runs in progress may still use. It is not
	// part of TokensLeftToday.
	TokensReserved int
	// MergingStopped says that no pull request is merged by itself now.
	MergingStopped bool
	// Plan is what was looked at before, for work of KindPlan.
	Plan *PlanState
	// Triage is set if the work is to be triaged before it is begun, and Split if it was split.
	Triage *TriageState
	Split  *SplitState
}

// Concurrency says how much work is run at once.
type Concurrency struct {
	Works int
	// Unasked is how many of them may be work that nobody asked for: looking for defects, and changing
	// them until a person asks for a correction.
	Unasked int
	// Workspaces is how many workspaces all runs together may have at once. 0 bounds nothing.
	Workspaces int
}

// LockName names what only one of all processes does at a time.
type LockName string

const (
	// LockMerging is held from judging a pull request until it is merged.
	LockMerging LockName = "merging"
	// LockRepository is held while the shared repository is written.
	LockRepository LockName = "repository"
)

// Lock is held until Release, which may be called more than once. Check fails if it is not held any more.
type Lock interface {
	Check(ctx context.Context) error
	Release()
}

// DailyLimits bound what is done in a day, which is a day in UTC.
type DailyLimits struct {
	// Works is how much work may begin, and Tokens how many tokens all runs may use.
	Works, Tokens int
	// WorkTokens is how many tokens one piece of work may use. Work only begins while that many are left:
	// it is not cut off in the middle, and the limit holds.
	WorkTokens int
}

// Leftover is a workplace that an ended run did not remove.
type Leftover struct {
	RunID string
	Place workplace.Workplace
}

// Ending is how a run leaves its work.
type Ending struct {
	// State is any but StateRunning. StateQueued and StateWaiting do not count the attempt.
	State       State
	Error       string
	FailureCode string
	// PullRequestURL, if empty, leaves the one that is stored.
	PullRequestURL string
	CI             CI
	// Merged says that the pull request is merged.
	Merged bool
	// MergeNote says why the pull request was not merged by itself. MergedCommit, if set, is the commit that
	// the application's merge made: it is watched. Edited says that a person added to the pull request.
	MergeNote    MergeNote
	MergedCommit string
	Edited       bool
	// WaitFor is set in StateWaiting only.
	WaitFor WaitingFor
	// Plan is what a plan came to. With StateFailed it has what was looked at, and no proposals.
	Plan *PlanResult
	// Triage is set if the run was a triage, and Split if it looked at what is left of a split task.
	Triage *TriageResult
	Split  *SplitResult
	// Question is what a person is asked, with WaitingForHuman.
	Question *Question
	// Delay is how long StateWaiting lasts: until the next try, or until the question is given up.
	Delay time.Duration
	// NextDay, with StateQueued, has the work wait until the day after the one the run began in.
	NextDay bool
	// NotBegun, with StateCanceled, has the work not count for the limit of the day.
	NotBegun bool
	// Stop is why no new work may be started until a person resumes it, which is a credential that was
	// not accepted. Empty leaves that as it is.
	Stop string
}

// Status is a summary for the people who look after the application.
type Status struct {
	Paused      bool   `json:"paused"`
	PauseReason string `json:"pause_reason,omitempty"`
	// Works counts the stored work by state.
	Works map[State]int `json:"works"`
	// Failures counts the stored failed work by reason.
	Failures map[string]int `json:"failures"`
	// UnansweredQuestions is how much work waits for a person.
	UnansweredQuestions int `json:"unanswered_questions"`
	// Running is the work that runs are in progress of.
	Running []string `json:"running"`
	// OldestQueuedSeconds is the longest that work now in the queue has waited for its turn.
	OldestQueuedSeconds int `json:"oldest_queued_seconds"`
	TodayStarted        int `json:"today_started"`
	TodayTokens         int `json:"today_tokens"`
	// DailyWorks and DailyTokens are the limits of TodayStarted and TodayTokens.
	// MergingStopped is why no pull request is merged by itself, empty if they are.
	MergingStopped string `json:"merging_stopped,omitempty"`
	// PlanningStopped is why no defects are looked for, empty if they are. Proposals counts what plans found.
	PlanningStopped string          `json:"planning_stopped,omitempty"`
	Proposals       map[Outcome]int `json:"proposals"`
	// Of the stored work, Merged have a merged pull request, MergedUnedited of those with no change that a person
	// requested or made, AutoMerged were merged by the application and Reverted were taken back after that.
	Merged         int `json:"merged"`
	MergedUnedited int `json:"merged_unedited"`
	AutoMerged     int `json:"auto_merged"`
	Reverted       int `json:"reverted"`
	// Splits counts the stored work that was split, by state, and Replans how often parts were added to one.
	Splits      map[State]int `json:"splits"`
	Replans     int           `json:"replans"`
	DailyWorks  int           `json:"daily_works"`
	DailyTokens int           `json:"daily_tokens"`
	// The averages are over the stored work that succeeded or failed.
	AverageSeconds int `json:"average_seconds"`
	AverageTokens  int `json:"average_tokens"`
}

// Store keeps the work. What a run changes, it changes only while it is the run in charge; after that
// these methods return ErrLeaseLost.
type Store interface {
	// Migrate brings the store's schema up to date. It can be repeated.
	Migrate(ctx context.Context) error

	// Add stores new work. With a key that was used before, it returns the work of that time. It returns
	// ErrTaken for an issue that NewIssues would leave out.
	Add(ctx context.Context, id string, submission Submission) (Work, error)
	// NewIssues returns those of the issues whose mark is not used up and that have no open work. A mark is used up
	// when work is added for it, or when it is found while the issue has work that the model has seen. It is
	// remembered for longer than its work.
	NewIssues(ctx context.Context, issues []codehost.Issue) ([]codehost.Issue, error)
	// DueSchedules takes the schedules as they are now, and returns those whose time has come. The times before a
	// schedule was first seen, or had another time, do not count. A schedule stays due until Add stores its work, or
	// SkipSchedule. Add returns ErrTaken if it is not due any more.
	DueSchedules(ctx context.Context, schedules []repoconfig.Schedule) ([]Due, error)
	SkipSchedule(ctx context.Context, name string, at time.Time) error
	Get(ctx context.Context, id string) (Work, error)
	// List returns the newest work first.
	List(ctx context.Context) ([]Work, error)
	// Cancel ends work that is not running, and marks work that is: its run is told by Renew.
	Cancel(ctx context.Context, id, by string) (Work, error)
	// Answer stores the answer to the question the work waits for, and queues the work again.
	Answer(ctx context.Context, id string, number int, answer, by string) (Work, error)
	Pause(ctx context.Context, reason, by string) error
	Resume(ctx context.Context, by string) error
	// SetTriage records whether the repository asks for tasks to be triaged.
	SetTriage(ctx context.Context, on bool) error
	Status(ctx context.Context) (Status, error)

	// Expire ends the runs whose lease has run out, and queues their work again. It says whether there was
	// one.
	Expire(ctx context.Context) (bool, error)
	// Fire does what the timers that are due stand for, each once.
	Fire(ctx context.Context) error
	// Unmerged returns work that is not known to be merged and that other work waits for, if it has ended
	// or asks a person: no run looks at its pull request then. It may
	// return a part, and another one each time.
	Unmerged(ctx context.Context) ([]Work, error)
	// SettleMerge records that such work, or work of Reviewed, was merged, which can queue the work that waited for it, or
	// that it never will be, which cancels that work. head is the last commit of its pull request, empty if that
	// is not known.
	SettleMerge(ctx context.Context, id string, merged bool, head string) error
	// Watched returns the changes that were merged by itself and are still to be looked at.
	Watched(ctx context.Context) ([]Watched, error)
	SettleWatch(ctx context.Context, id string, verdict Verdict) error
	Leftovers(ctx context.Context) ([]Leftover, error)
	// Unended returns the ids of the work that has not ended.
	Unended(ctx context.Context) ([]string, error)
	// Claim starts a run of the next work. It returns false if there is none, or as many runs are in progress
	// as may be. No new work begins when the limits of the day are reached.
	Claim(ctx context.Context, runID string, lease time.Duration) (Claim, bool, error)
	// TakeSlot gives the run one of the workspaces that all runs may have at once, or says that none is
	// free. The caller names the slot, so that asking again after a lost answer takes no second one. It
	// returns ErrLeaseLost if the run is over. FreeSlot may be called again.
	TakeSlot(ctx context.Context, runID, slot string) (taken bool, err error)
	FreeSlot(ctx context.Context, slot string) error
	// Lock waits for the lock of that name.
	Lock(ctx context.Context, name LockName) (Lock, error)
	// Lead says whether this process does what is done between the runs, and has it do so from now on if
	// no other does.
	Lead(ctx context.Context) (bool, error)
	// MergingStopped says whether no pull request is merged by itself now.
	MergingStopped(ctx context.Context) (bool, error)
	// Renew extends the lease, or returns ErrLeaseLost. If the work was canceled it extends the lease,
	// for the run to clean up, and returns ErrCanceled.
	Renew(ctx context.Context, runID string, lease time.Duration) error
	SaveBase(ctx context.Context, runID string, base gitrepo.Base) error
	SavePublication(ctx context.Context, runID string, publication Publication) error
	AddUsage(ctx context.Context, runID string, steps, tokens int) error
	// AddPlace and RemovePlace record what a run made on the platform. They work for ended runs too.
	AddPlace(ctx context.Context, runID string, place workplace.Workplace) error
	RemovePlace(ctx context.Context, runID string, place workplace.Workplace) error
	Finish(ctx context.Context, runID string, ending Ending) error
	// DueNotices returns what a person has to be told now and is not known to have been told today. The
	// notices have no Text yet.
	DueNotices(ctx context.Context) ([]Notice, error)
	// NoticeTried records whether the notice was sent, and the thread that notices go to, 0 if that is
	// still not known.
	NoticeTried(ctx context.Context, id string, thread int, sent bool) error
	// NextDelivery hands out a comment that is due to be written on an issue. It is handed out again some time later,
	// unless Delivered is called.
	NextDelivery(ctx context.Context) (Delivery, bool, error)
	// Delivered records that the comment is there, or with 0 that it never will be.
	Delivered(ctx context.Context, id string, comment int64) error
	// OpenQuestions returns the questions that work waits for the answer of and that an issue has a comment for.
	OpenQuestions(ctx context.Context) ([]OpenQuestion, error)
	// Heard records that the question had no reply at its Time. Fire gives such a question up only when that was after
	// the deadline, or a day later: a reply that was written in time is not missed.
	Heard(ctx context.Context, question OpenQuestion) error
	// Reviewed returns ended work whose pull request may be open, for some time after the work ended. It may return a
	// part, and another one each time.
	Reviewed(ctx context.Context) ([]Reviewed, error)
	// Revise queues such work again for the request in these reviews. It returns ErrTaken if the work is not such
	// work any more, one of the reviews was seen to or no new work may begin now, and ErrTooManyRevisions after MaxRevisions. Then the work is
	// not looked at any more.
	Revise(ctx context.Context, id string, reviews []int64, revision Revision) error
	// Prune deletes work that ended longer ago than retention, unless open work depends on it, or it is the last of
	// a schedule and its pull request is not known to be merged.
	Prune(ctx context.Context, retention time.Duration) error
}

// Journal is how a run records what must survive it.
type Journal interface {
	// LockMerging waits until no other run judges or merges a pull request.
	LockMerging(ctx context.Context) (Lock, error)
	// TakeSlot waits until there may be one more workspace. release gives that up again.
	TakeSlot(ctx context.Context) (release func(), err error)
	SaveBase(ctx context.Context, base gitrepo.Base) error
	SavePublication(ctx context.Context, publication Publication) error
	// Confirm returns an error unless the run is still in charge and not canceled. Call it before
	// anything that others see.
	Confirm(ctx context.Context) error
	// Used adds to what the work has used.
	Used(steps, tokens int)
	PlaceOpened(ctx context.Context, place workplace.Workplace)
	PlaceClosed(ctx context.Context, place workplace.Workplace)
	// MergingStopped is Claim.MergingStopped as it is now: it can change while the run goes on.
	MergingStopped(ctx context.Context) (bool, error)
}

// Result is what a run came to: a pull request, or a question that has to be answered first.
type Result struct {
	PullRequestURL string
	// CI is what became of the pull request, if that is known.
	CI CI
	// Merged says that the pull request is merged, and MergedCommit, MergeNote and Edited are as in Ending.
	Merged       bool
	MergedCommit string
	MergeNote    MergeNote
	Edited       bool
	// LookAgain, if not zero, is when to look at the pull request's CI: the work goes on.
	LookAgain time.Duration
	Question  *Question
	// Plan is what work of KindPlan came to.
	Plan *PlanResult
	// Triage and Split are as in Ending.
	Triage *TriageResult
	Split  *SplitResult
}

// Settings are the settings of the repository that count between runs.
type Settings struct {
	Schedules []repoconfig.Schedule
	Triage    bool
}

// Runner does the work of one run.
type Runner interface {
	// Run must return when ctx is done. With an error only PullRequestURL, CI, Plan and Triage count.
	Run(ctx context.Context, claim Claim, journal Journal) (Result, error)
	// Merge looks at the pull request of work that no run is looking after. The string is its last commit.
	Merge(ctx context.Context, w Work) (Merge, string, error)
	// Issues returns the issues that work may begin for, without their texts, and Issue one of them as it is now,
	// or codehost.ErrIssueNotReady.
	Issues(ctx context.Context) ([]codehost.Issue, error)
	Issue(ctx context.Context, number int) (codehost.Issue, error)
	// Settings returns what of the repository's settings is needed between runs, as its default branch has them now.
	Settings(ctx context.Context) (Settings, error)
	// Notify sends a notice, and returns the thread that notices go to. That can be known with an error too.
	Notify(ctx context.Context, notice codehost.Notice) (thread int, err error)
	// Comment and Replies are those of codehost.Host.
	Comment(ctx context.Context, comment codehost.Comment) (id int64, err error)
	Replies(ctx context.Context, issue int, after int64) ([]codehost.Reply, error)
	// Reviews returns what people want of the work's pull request, leaving out the reviews that were seen to.
	Reviews(ctx context.Context, w Work, seen []int64) (codehost.Reviews, error)
	// AfterMerge looks at the CI of a change that was merged by itself, and takes it back if it broke it.
	AfterMerge(ctx context.Context, merged Watched) (Verdict, error)
	// CleanUp removes a workplace that an earlier run left.
	CleanUp(ctx context.Context, leftover Leftover) error
	// Forget removes what is kept between the runs of any work but that which unended returns. It asks
	// after it has looked at what is kept, as work can begin meanwhile.
	Forget(unended func() ([]string, error)) error
}
