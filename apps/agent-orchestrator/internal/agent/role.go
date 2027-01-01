package agent

import (
	"context"
	"slices"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

// role is what sets the kinds of job apart: work, review, plan and triage.
type role struct {
	tools []llm.Tool
	// delivers is the tool that hands over what the run was for.
	delivers string
	system   func(instructions string) string
	reminder string
	// end carries out a tool that ends the run: see toolbox.end.
	end func(ctx context.Context, t *toolbox, name, arguments string, noRoom error) (Outcome, string, error)
}

// role is the role of the toolbox's job. A triage and a plan have a Reader too, so they are looked for before
// a review.
func (t *toolbox) role() role {
	switch {
	case t.triage != nil:
		return triageRole(*t.triage)
	case t.plan:
		return planRole(t.refactoring)
	case t.reader != nil:
		return reviewRole()
	}
	return workRole(t.ask != nil)
}

func triageRole(job TriageJob) role {
	name := job.tool().Function.Name
	return role{
		tools:    job.tools(),
		delivers: name,
		system:   job.message,
		reminder: "Use a tool. Call " + name + " when you have read enough.",
		// Whatever the model calls, a job that only reads ends with nothing but its report.
		end: func(_ context.Context, _ *toolbox, _, arguments string, _ error) (Outcome, string, error) {
			triaged, problem := parseTriage(arguments, job)
			if problem != "" {
				return Outcome{}, "error: " + problem, nil
			}
			return Outcome{Triaged: &triaged}, "", nil
		},
	}
}

func planRole(refactoring bool) role {
	offered := planTools
	if refactoring {
		offered = refactoringTools
	}
	return role{
		tools:    offered,
		delivers: toolPropose,
		system:   func(instructions string) string { return planMessage(instructions, refactoring) },
		reminder: "Use a tool. Call submit_proposals when you have read the files.",
		end: func(_ context.Context, _ *toolbox, _, arguments string, _ error) (Outcome, string, error) {
			proposals, problem := parseProposals(arguments, refactoring)
			if problem != "" {
				return Outcome{}, "error: " + problem, nil
			}
			return Outcome{Proposed: &Proposed{Proposals: proposals}}, "", nil
		},
	}
}

func reviewRole() role {
	return role{
		tools:    reviewTools,
		delivers: toolSubmitReview,
		system:   reviewMessage,
		reminder: "Use a tool. Call submit_review when you have read the change.",
		end: func(_ context.Context, _ *toolbox, _, arguments string, _ error) (Outcome, string, error) {
			report, problem := parseReport(arguments)
			if problem != "" {
				return Outcome{}, "error: " + problem, nil
			}
			return Outcome{Review: &report}, "", nil
		},
	}
}

func workRole(mayAsk bool) role {
	offered := tools
	if mayAsk {
		offered = append(slices.Clone(tools), askTool)
	}
	return role{
		tools:    offered,
		delivers: toolFinish,
		system:   func(instructions string) string { return systemMessage(instructions, mayAsk) },
		reminder: "Use a tool. Call finish when the work is done.",
		end: func(ctx context.Context, t *toolbox, name, arguments string, noRoom error) (Outcome, string, error) {
			if name == toolFinish {
				return t.finish(ctx, arguments)
			}
			if noRoom != nil {
				return Outcome{}, "error: " + noRoom.Error(), nil
			}
			question, problem := parseQuestion(arguments)
			if problem != "" {
				return Outcome{}, "error: " + problem, nil
			}
			problem, err := t.ask(ctx, question)
			return Outcome{Question: &question}, problem, err
		},
	}
}
