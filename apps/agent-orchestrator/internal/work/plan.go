package work

import (
	"fmt"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/plantask"
)

// Kind is what work is for. Empty is work that somebody asked for.
type Kind string

const (
	// KindPlan is a look for defects. It changes nothing.
	KindPlan Kind = "plan"
	// KindDefect corrects a defect that a plan found. Nobody asked for it.
	KindDefect Kind = "defect"
	// KindRefactor restructures what a plan proposed. Nobody asked for it.
	KindRefactor Kind = "refactor"
)

// Unasked says that the work changes something that nobody asked for: a person decides about it.
func (k Kind) Unasked() bool { return k == KindDefect || k == KindRefactor }

const (
	// MaxOpenProposals is how much work from plans may be open, or have an open pull request, before no more
	// is looked for.
	MaxOpenProposals = 5
	// Of the last RejectionWindow pull requests of plans that people decided about, RejectionLimit closed
	// ones stop the planning.
	RejectionWindow = 10
	RejectionLimit  = 5
	// So many proposals in a row that come to nothing stop the planning too: nobody is asked about those.
	nothingLimit = 5
)

// Outcome is what became of a proposal. Empty means that it is open.
type Outcome string

const (
	// OutcomeMerged and OutcomeClosed are a person's decision about the pull request.
	OutcomeMerged Outcome = "merged"
	OutcomeClosed Outcome = "closed"
	// OutcomeFailed is work that ended without a pull request, and OutcomeNotFound work that found nothing
	// to change.
	OutcomeFailed   Outcome = "failed"
	OutcomeNotFound Outcome = "not_found"
)

// Proposal is what an earlier plan found: a defect, or a refactoring.
type Proposal struct {
	ID, Area, File, Title string
	Outcome               Outcome
	// Work is the work that corrects it, with an empty ID if that is stored no longer.
	Work Work
}

// PlanState is what a plan is told of the plans before it.
type PlanState struct {
	Looked map[string]plantask.Looked
	// Proposals are the open ones, and the recent ones of each area.
	Proposals []Proposal
	// Decided are the latest outcomes of proposals since planning was resumed, the latest first.
	Decided []Outcome
	// Stopped says that planning is stopped until a person resumes it.
	Stopped bool
}

// NewProposal is a defect to be corrected, or a refactoring to be made.
type NewProposal struct {
	// Kind is KindDefect or KindRefactor.
	Kind        Kind
	File, Title string
	// Issue is what the agent that corrects it is told.
	Issue string
}

// PlanResult is what a plan came to.
type PlanResult struct {
	// Area and Digest are what was looked at, empty if nothing was.
	Area, Digest string
	Proposals    []NewProposal
	// Settled are the open proposals that are decided now.
	Settled map[string]Outcome
	// Stop is why planning is stopped from now on, or empty.
	Stop string
}

// PlanningStops says why no more defects are to be looked for, or nothing. decided is the latest first.
func PlanningStops(decided []Outcome) string {
	closed, asked, nothing := 0, 0, 0
	for i, outcome := range decided {
		switch outcome {
		case OutcomeClosed, OutcomeMerged:
			if asked < RejectionWindow {
				asked++
				if outcome == OutcomeClosed {
					closed++
				}
			}
		case OutcomeFailed, OutcomeNotFound:
			if i < nothingLimit {
				nothing++
			}
		}
	}
	switch {
	case closed >= RejectionLimit:
		return fmt.Sprintf("people closed %d of the last %d pull requests for defects that were found", closed, asked)
	case nothing >= nothingLimit:
		return fmt.Sprintf("the last %d defects that were found came to no pull request", nothing)
	}
	return ""
}
