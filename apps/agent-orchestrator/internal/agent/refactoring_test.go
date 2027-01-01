package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

func refactoring(file string) map[string]any {
	p := proposal(file)
	p["kind"] = "refactoring"
	return p
}

func toolSchemas(t *testing.T, job Job) string {
	t.Helper()
	box := newToolbox(job)
	data, err := json.Marshal(box.offered())
	if err != nil {
		t.Fatal(err)
	}
	return box.system("") + string(data)
}

// What was measured is the prompt without refactoring, so it must not change by the feature.
func TestAPlannerHearsOfRefactoringOnlyIfAsked(t *testing.T) {
	off := toolSchemas(t, planJob(Job{}))
	on := toolSchemas(t, planJob(Job{Refactoring: true}))

	if strings.Contains(off, `"kind"`) || !strings.Contains(off, "No refactoring") {
		t.Errorf("without refactoring: %s", off)
	}
	if !strings.Contains(on, `"kind"`) || strings.Contains(on, "No refactoring") {
		t.Errorf("with refactoring: %s", on)
	}
}

func TestAProposalNamesItsKind(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(5, propose(proposal("a.go"), refactoring("a.go")))}}

	outcome, err := New(model, testContextTokens, planJob(Job{Refactoring: true})).Run(context.Background(), "the directory")

	if err != nil || outcome.Proposed == nil || len(outcome.Proposed.Proposals) != 2 ||
		outcome.Proposed.Proposals[0].Refactoring() || !outcome.Proposed.Proposals[1].Refactoring() {
		t.Fatalf("outcome %+v, err %v", outcome.Proposed, err)
	}
}

func TestAKindThatWasNotAskedForIsNotUnderstood(t *testing.T) {
	unknown := proposal("a.go")
	unknown["kind"] = "feature"
	for name, tc := range map[string]struct {
		asked bool
		call  llm.ToolCall
	}{
		"refactoring not asked for": {call: propose(refactoring("a.go"))},
		"an unknown kind":           {asked: true, call: propose(unknown)},
	} {
		model := &fakeModel{replies: []llm.Response{turn(5, tc.call), turn(5, propose())}}

		outcome, err := New(model, testContextTokens, planJob(Job{Refactoring: tc.asked})).Run(context.Background(), "the directory")

		if err != nil || outcome.Proposed == nil || len(outcome.Proposed.Proposals) != 0 || outcome.Steps != 2 {
			t.Errorf("%s: outcome %+v, err %v", name, outcome, err)
		}
	}
}
