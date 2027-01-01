// Package codehost is what the orchestrator needs from the service that hosts the repository.
// GitHub is the only implementation planned; everything specific to it stays behind Host.
package codehost

import (
	"context"
	"errors"
	"time"
)

// Remote is where to fetch from and push to. Token is a credential: it stays in the
// Application and is never written to the shared Volume or a workspace.
type Remote struct {
	URL   string
	Token string
}

// PullRequest describes the pull request to open from a branch that was already pushed. Title
// and Summary are the model's words: a Host must not let them act on the hosting service.
type PullRequest struct {
	Branch string
	// Base is the branch to merge into.
	Base    string
	Title   string
	Summary string
	// Checks are the repository's checks, in their order. Empty means that none is configured.
	Checks []Check
	// ChangedTests are the existing test files that the change modifies or deletes. The paths were
	// chosen in the workspace.
	ChangedTests []ChangedFile
	// Generated are the files that the repository's generator made again, which were not reviewed.
	Generated []string
	// Issue is the number of the issue that the merge closes, 0 if there is none.
	Issue int
	// Found says that a model found the defect that the change is for, and nobody asked for it.
	Found bool
	// Refactoring says that the change is meant to keep the behaviour. Only with Found.
	Refactoring bool
	Overlaps    Overlaps
	// Review is what a model found that read the change. Nil means that the repository's settings turn it off.
	Review *Review
	// Text, if set, is the whole description, in the application's own words. Nothing else above is described.
	Text string
}

// Review is the outcome of a model's review of a commit. It has Findings, or none were found, or Failure
// says why there is no outcome.
type Review struct {
	// Partial says that the reviewer was not shown the whole change at once, so it may not have seen all of it.
	Partial  bool `json:",omitempty"`
	Commit   string
	Findings []Finding
	// Failure is one of the application's own words, never an error's text.
	Failure string
}

// Finding is one thing a review found. A model wrote File and Problem.
type Finding struct {
	Severity string
	File     string
	Line     int
	Problem  string
}

// Overlaps are the other open pull requests that change the same files.
type Overlaps struct {
	PullRequests []Overlap
	// Partial says that not everything could be looked at.
	Partial bool
}

// Overlap is a pull request with so many files in common.
type Overlap struct {
	Number int
	Files  int
}

// Issue is an issue that a person who may write to the repository marked for the application to work on.
type Issue struct {
	Number int
	// Mark identifies the time that the label was put on the issue. Taking the label off and putting it on
	// again makes another one.
	Mark     string
	MarkedBy string
	// Title and Body can be anybody's words. They are left out of lists.
	Title string
	Body  string
	// Rewritten says that somebody who may not write to the repository changed the text after the mark: the person
	// who marked the issue has not seen it. It is not known in lists.
	Rewritten bool
}

// ErrIssueNotReady means that no work may begin for the issue as it is now.
var ErrIssueNotReady = errors.New("no work may begin for the issue")

// Check is the result of one check. One that failed keeps a pull request from being opened, so a
// check has either passed or was not needed.
type Check struct {
	Name string
	// Skipped says that no changed file called for the check.
	Skipped bool
}

// ChangedFile is a file that existed before.
type ChangedFile struct {
	Path    string
	Deleted bool
}

// Existing is a pull request that was found.
type Existing struct {
	URL    string
	Number int
	// Merged says that its change is in the base branch.
	Merged bool
	// Closed says that somebody closed it without merging it.
	Closed bool
	// Head is the commit its branch had last.
	Head string
}

// CIState is what the hosting service's CI says about a commit.
type CIState int

const (
	// CINone means that nothing ran, or nothing but what was skipped.
	CINone CIState = iota
	CIPending
	CIPassed
	CIFailed
	// CINotRun means that something did not run, or was stopped, without any of it having failed.
	CINotRun
)

// CIReport is the result of CI on one commit.
type CIReport struct {
	State CIState
	// Started is, in CIPending, when the last of the runs that are not done was started: to run one again
	// starts it anew. It is zero if that is not told.
	Started time.Time
	// Failures are the jobs that failed, in CIFailed. There may be more than are listed.
	Failures []CIFailure
	// Passed are the workflows that succeeded.
	Passed []string
}

// CIFailure is a job that ran and failed. Everything in it can hold what the change printed.
type CIFailure struct {
	Workflow string
	Job      string
	// Steps are the names of the steps that failed.
	Steps []string
	// Log is the part of the job's log that ends with the failure. It is empty if there is no log.
	Log string
}

// ErrCIUnreadable means that the results of CI cannot be read, such as with a token that may not.
var ErrCIUnreadable = errors.New("the results of CI cannot be read")

// ChangeRequest is a review in which a person who may write to the repository requested changes.
type ChangeRequest struct {
	ID   int64
	By   string
	Text string

	submitted time.Time
}

// Reviews is what people want of a pull request.
type Reviews struct {
	// PullRequest is its number. If it is not open, there are no Requests.
	PullRequest  int
	Open, Merged bool
	// Head is the last commit of its branch.
	Head string
	// Requests are those that still stand, oldest first.
	Requests []ChangeRequest
}

// Notice is something that the people who look after the application have to know.
type Notice struct {
	// ID is a random one, so that nobody can guess it. It tells whether the notice is there already.
	ID string
	// Text is the application's own words. The repository may be public: it holds nothing from an issue,
	// the model or a command.
	Text string
	// Again says that it was tried before, so that it may be there, and Time when it was tried first.
	Again bool
	Time  time.Time
	// Thread is where the notices go, 0 if that is not known. ThreadID is a random one that it is found by.
	Thread   int
	ThreadID string
}

// Comment is what the application writes on the issue that work is for.
type Comment struct {
	// ID is a random one, as that of a Notice.
	ID    string
	Issue int
	// Lead and Text are the application's own words. Quote, between them, is the model's: a Host must not let it act
	// on the hosting service. Quote and Text can be empty.
	Lead, Quote, Text string
	// Again says that it was tried before, so that it may be there, and Time when it was tried first.
	Again bool
	Time  time.Time
}

// ErrIssueGone means that the issue was deleted or moved away.
var ErrIssueGone = errors.New("the issue is gone")

// Reply is a comment of a person who may write to the repository.
type Reply struct {
	ID int64
	By string
	// Text has no hidden characters, and is not empty.
	Text string
}

// Host is the repository's hosting service.
type Host interface {
	Remote(ctx context.Context) (Remote, error)
	// OpenPullRequest returns the URL of the new pull request.
	OpenPullRequest(ctx context.Context, request PullRequest) (string, error)
	// UpdatePullRequest has the description of an open pull request match a new commit. The title stays.
	UpdatePullRequest(ctx context.Context, number int, request PullRequest) error
	// Notify adds the notice to its thread, and begins one if there is none. It returns the thread,
	// also with an error if it is known.
	Notify(ctx context.Context, notice Notice) (thread int, err error)
	// Comment writes on an issue and returns the comment's id, or ErrIssueGone.
	Comment(ctx context.Context, comment Comment) (id int64, err error)
	// Replies returns what people who may write to the repository have written on the issue after the comment
	// with that id, oldest first. What the application wrote is left out, whatever its account.
	Replies(ctx context.Context, issue int, after int64) ([]Reply, error)
	// MarkedIssues returns the open issues with the label that work may begin for, oldest first: the label was put
	// there by a person who may write to the repository, nobody is assigned, and no open pull request is linked.
	MarkedIssues(ctx context.Context, label string) ([]Issue, error)
	// MarkedIssue looks at one issue as it is now, and returns ErrIssueNotReady unless it is such an issue.
	MarkedIssue(ctx context.Context, label string, number int) (Issue, error)
	// Overlaps looks for other open pull requests than the branch's that change one of the paths. With an error
	// it returns what it has found until then.
	Overlaps(ctx context.Context, branch string, paths []string) (Overlaps, error)
	// File returns a file of the default branch, or fs.ErrNotExist.
	File(ctx context.Context, path string, maxBytes int) ([]byte, error)
	// PullState looks at a pull request before it is merged.
	PullState(ctx context.Context, number int) (PullState, error)
	// SetDraft makes the pull request a draft, or not one any more.
	SetDraft(ctx context.Context, nodeID string, draft bool) error
	// Merge merges the pull request if its branch still has commit, and returns the commit on the base branch.
	// It returns ErrHeadMoved or ErrMergeRefused if it does not.
	Merge(ctx context.Context, number int, commit, title, message string) (string, error)
	MergeRules(ctx context.Context, branch string) (MergeRules, error)
	// Commit returns the commit that a branch or an id names.
	Commit(ctx context.Context, ref string) (CommitState, error)
	// Reviews returns what people want of the pull request of a branch, leaving out the reviews that were seen to.
	Reviews(ctx context.Context, branch string, seen []int64) (Reviews, error)
	// CI returns what CI says about a commit.
	CI(ctx context.Context, commit string) (CIReport, error)
	// BranchCI is CI as far as a push of the commit to the branch started it.
	BranchCI(ctx context.Context, commit, branch string) (CIReport, error)
	// FindPullRequest looks for the pull request of a branch, whatever its state. The bool is false
	// if there never was one.
	FindPullRequest(ctx context.Context, branch string) (Existing, bool, error)
}
