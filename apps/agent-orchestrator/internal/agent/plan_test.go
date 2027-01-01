package agent

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

func propose(proposals ...map[string]any) llm.ToolCall {
	if proposals == nil {
		proposals = []map[string]any{}
	}
	return call("submit_proposals", map[string]any{"proposals": proposals})
}

func proposal(file string) map[string]any {
	return map[string]any{"file": file, "line": 3, "title": "It panics", "problem": "An empty name panics.", "test": "Call it with an empty name."}
}

func planJob(job Job) Job {
	job.Plan, job.Reader, job.Limits = true, fakeReader{files: map[string]string{"a.go": "one\ntwo\n"}}, testLimits
	return job
}

func TestAPlannerReadsAndProposesAndDoesNothingElse(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{
		turn(5, command("rm -rf /"), call("write_file", map[string]string{"path": "a.go", "content": "x"}),
			call("finish", map[string]string{"title": "t"}), call("read_diff", map[string]string{})),
		turn(5, call("read_file", map[string]string{"path": "a.go"}), propose(proposal("./a.go"))),
	}}
	workspace := &fakeWorkspace{}

	outcome, err := New(model, testContextTokens, planJob(Job{
		Workspace: workspace,
		Verify:    func(context.Context, Outcome) (string, error) { return "", errors.New("verified a plan") },
		Ask:       func(context.Context, Question) (string, error) { return "", errors.New("asked") },
	})).Run(context.Background(), "the directory")

	want := []Proposal{{File: "a.go", Line: 3, Title: "It panics", Problem: "An empty name panics.", Test: "Call it with an empty name."}}
	if err != nil || !reflect.DeepEqual(outcome.Proposed, &Proposed{Proposals: want}) || outcome.Review != nil || outcome.Steps != 2 {
		t.Fatalf("outcome %+v, err %v", outcome, err)
	}
	if len(workspace.commands) != 0 || len(workspace.written) != 0 {
		t.Errorf("the planner used the workspace: %v %v", workspace.commands, workspace.written)
	}
}

func TestAPlannerIsOfferedOnlyWhatReadsAndReports(t *testing.T) {
	box := newToolbox(planJob(Job{Ask: func(context.Context, Question) (string, error) { return "", nil }}))

	var names []string
	for _, tool := range box.offered() {
		names = append(names, tool.Function.Name)
	}

	if want := []string{"read_file", "search", "list_files", "submit_proposals"}; !slices.Equal(names, want) {
		t.Errorf("offered %v, want %v", names, want)
	}
	if box.ends(toolFinish) || box.ends(toolAsk) || box.ends(toolSubmitReview) || !box.ends(toolPropose) {
		t.Error("only submit_proposals ends a plan")
	}
	if system := box.system("Rules."); !strings.Contains(system, "defects") || !strings.HasSuffix(system, "Rules.") {
		t.Errorf("system %q", system)
	}
}

func TestProposalsThatAreNotUnderstoodAreNone(t *testing.T) {
	tooLong := proposal("a.go")
	tooLong["problem"] = strings.Repeat("x", maxProblemRunes+1)
	outside := proposal("../secret")
	noTest := proposal("a.go")
	noTest["test"] = " "
	title := proposal("a.go")
	title["title"] = "two\nlines"
	for name, arguments := range map[string]llm.ToolCall{
		"missing":  call("submit_proposals", map[string]any{}),
		"too many": propose(proposal("a.go"), proposal("a.go"), proposal("a.go"), proposal("a.go")),
		"too long": propose(tooLong),
		"outside":  propose(outside),
		"no test":  propose(noTest),
		"title":    propose(title),
	} {
		model := &fakeModel{replies: []llm.Response{turn(5, arguments), turn(5, propose())}}

		outcome, err := New(model, testContextTokens, planJob(Job{})).Run(context.Background(), "the directory")

		if err != nil || outcome.Proposed == nil || len(outcome.Proposed.Proposals) != 0 || outcome.Steps != 2 {
			t.Errorf("%s: outcome %+v, err %v", name, outcome, err)
		}
	}
}

func TestClaudePlansWithTheReadingToolsOnly(t *testing.T) {
	limits := Limits{Steps: 10, Tokens: 1000, Duration: time.Minute}
	c, dir := fakeClaude(t, "plans", nil, limits)
	c = NewClaude(c.options, Job{Plan: true, Reader: fakeReader{}, Limits: limits})
	c.finishGrace, c.unconfined = 200*time.Millisecond, true

	outcome, err := c.Run(context.Background(), "the area")

	if err != nil || outcome.Proposed == nil || len(outcome.Proposed.Proposals) != 1 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	if got := readFile(t, filepath.Join(dir, "tools")); got != "list_files read_file search submit_proposals" {
		t.Errorf("tools = %q", got)
	}
}
