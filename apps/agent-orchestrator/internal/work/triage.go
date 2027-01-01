package work

// Triage is the look at a task before it is begun: how urgent it is, what has to be merged first, and
// whether it is too large for one pull request. A task that is split becomes a parent of its parts. The
// parent changes nothing itself: when no part is being worked on any more, a run of it looks at what is left.

const (
	// MaxReplans is how often parts are added to a task after it was split.
	MaxReplans = 1
	// MaxTriageCandidates is how much other work a triage is told of.
	MaxTriageCandidates = 30
)

const (
	// FailurePartClosed is a parent of which a person closed the pull request of a part: it is not made again.
	FailurePartClosed = "part_closed"
	// FailurePartsLeft is a parent of which something is left after all the parts that may be made.
	FailurePartsLeft = "parts_left"
	// FailurePartFailed is a parent of which a part was not merged and it cannot be found out what is left.
	FailurePartFailed = "part_failed"
)

// Candidate is other work that a task may be said to depend on. Title is the first line of its task.
type Candidate struct{ ID, Title string }

// TriageState is what the triage of work is told.
type TriageState struct{ Open []Candidate }

// NewPart is a part of a task that is to become work of its own. Issue is what the agent is told.
type NewPart struct {
	Title, Issue string
	// DependsOn are the numbers, from 1, of the earlier parts that have to be merged first.
	DependsOn []int
}

// TriageResult is what a triage came to.
type TriageResult struct {
	// Done is false if the triage is to be made again. Nothing else counts then.
	Done bool
	// Priority is empty if the triage came to nothing.
	Priority Priority
	// Reason is the model's words.
	Reason    string
	DependsOn []string
	Parts     []NewPart
}

// PartOutcome is what became of a part.
type PartOutcome string

const (
	PartMerged PartOutcome = "merged"
	// PartFailed is a part that ended without a pull request.
	PartFailed PartOutcome = "failed"
)

// PartState is a part as the check of its parent is told of it.
type PartState struct {
	Title          string
	Outcome        PartOutcome
	PullRequestURL string
}

// SplitState is what the check of a parent is told.
type SplitState struct{ Parts []PartState }

// SplitResult is what the check of a parent came to: parts that are still to be done, a failure, or with
// neither that the task is done.
type SplitResult struct {
	Parts []NewPart
	// Failure is the failure code, empty if there is none.
	Failure string
}

// Part is a part as its parent shows it.
type Part struct {
	ID             string `json:"id"`
	State          State  `json:"state"`
	Merged         bool   `json:"merged"`
	PullRequestURL string `json:"pull_request_url,omitempty"`
}
