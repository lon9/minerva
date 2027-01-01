package agent

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

// What each job is offered, told and may end with. It holds whatever else the job was given.
func TestToolboxByJob(t *testing.T) {
	ask := func(context.Context, Question) (string, error) { return "", nil }
	reader := struct{ Reader }{}
	triage := &TriageJob{}
	triageTool := triage.tool().Function.Name
	every := []string{toolRun, toolRead, toolWrite, toolFinish, toolAsk, toolDiff, toolSearch, toolList, toolSubmitReview, toolPropose, toolTriage, toolRemaining}

	for name, tc := range map[string]struct {
		job              Job
		offered          []string
		ends             []string
		delivers         string
		system, reminded string
	}{
		"work":             {Job{}, []string{toolRun, toolRead, toolWrite, toolFinish}, []string{toolFinish}, toolFinish, systemMessage("Rules.", false), "Call finish when"},
		"work that asks":   {Job{Ask: ask}, []string{toolRun, toolRead, toolWrite, toolFinish, toolAsk}, []string{toolFinish, toolAsk}, toolFinish, systemMessage("Rules.", true), "Call finish when"},
		"review":           {Job{Reader: reader, Ask: ask}, names(reviewTools), []string{toolSubmitReview}, toolSubmitReview, reviewMessage("Rules."), "Call submit_review when"},
		"plan":             {Job{Reader: reader, Plan: true, Ask: ask}, names(planTools), []string{toolPropose}, toolPropose, planMessage("Rules.", false), "Call submit_proposals when"},
		"triage, not plan": {Job{Reader: reader, Plan: true, Triage: triage}, names(triage.tools()), []string{triageTool}, triageTool, triage.message("Rules."), "Call " + triageTool + " when"},
	} {
		t.Run(name, func(t *testing.T) {
			box := newToolbox(tc.job)

			if got := names(box.offered()); !slices.Equal(got, tc.offered) {
				t.Errorf("offered = %v, want %v", got, tc.offered)
			}
			for _, tool := range every {
				if got, want := box.ends(tool), slices.Contains(tc.ends, tool); got != want {
					t.Errorf("ends(%s) = %v, want %v", tool, got, want)
				}
				if got, want := box.delivers(tool), tool == tc.delivers; got != want {
					t.Errorf("delivers(%s) = %v, want %v", tool, got, want)
				}
			}
			if got := box.system("Rules."); got != tc.system {
				t.Errorf("system = %q, want %q", got, tc.system)
			}
			if got := box.reminder(); !strings.Contains(got, tc.reminded) {
				t.Errorf("reminder = %q, want it to hold %q", got, tc.reminded)
			}
		})
	}
}

func names(offered []llm.Tool) []string {
	var out []string
	for _, tool := range offered {
		out = append(out, tool.Function.Name)
	}
	return out
}
