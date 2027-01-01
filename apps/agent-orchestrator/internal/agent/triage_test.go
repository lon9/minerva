package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

func triageJob(job Job, triage TriageJob) Job {
	job.Triage, job.Reader, job.Limits = &triage, fakeReader{files: map[string]string{"a.go": "one\n"}}, testLimits
	return job
}

func part(title string, after ...int) map[string]any {
	return map[string]any{"title": title, "description": "Do " + title + ".", "depends_on": after}
}

func TestATriageSaysHowUrgentTheTaskIsAndWhatComesFirst(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{
		turn(5, command("rm -rf /"), call("finish", map[string]string{"title": "t"})),
		turn(5, call("submit_triage", map[string]any{
			"priority": "high", "reason": " Users lose data. ", "depends_on": []string{"w1", "w1"},
			"parts": []any{part("the store"), part("the API", 1)},
		})),
	}}
	workspace := &fakeWorkspace{}

	outcome, err := New(model, testContextTokens, triageJob(Job{Workspace: workspace}, TriageJob{Split: true, Open: []string{"w1"}})).
		Run(context.Background(), "the task")

	want := &Triaged{Priority: "high", Reason: "Users lose data.", DependsOn: []string{"w1"}, Parts: []Part{
		{Title: "the store", Description: "Do the store."},
		{Title: "the API", Description: "Do the API.", DependsOn: []int{1}},
	}}
	if err != nil || !reflect.DeepEqual(outcome.Triaged, want) {
		t.Fatalf("outcome %+v, err %v", outcome.Triaged, err)
	}
	if len(workspace.commands) != 0 {
		t.Errorf("a triage ran commands: %v", workspace.commands)
	}
}

func TestATriageIsOfferedOnlyWhatReadsAndReports(t *testing.T) {
	for last, triage := range map[string]TriageJob{"submit_triage": {Split: true}, "submit_remaining": {Remaining: true}} {
		box := newToolbox(triageJob(Job{Ask: func(context.Context, Question) (string, error) { return "", nil }}, triage))

		var names []string
		for _, tool := range box.offered() {
			names = append(names, tool.Function.Name)
		}

		if want := []string{"read_file", "search", "list_files", last}; !slices.Equal(names, want) {
			t.Errorf("offered %v, want %v", names, want)
		}
		if !box.ends(last) || box.ends(toolFinish) || box.ends(toolAsk) {
			t.Errorf("only %s ends it", last)
		}
	}
}

func TestATriageThatIsNotUnderstoodIsToldWhy(t *testing.T) {
	valid := func(change func(map[string]any)) map[string]any {
		args := map[string]any{"priority": "low", "reason": "r", "depends_on": []string{}, "parts": []any{}}
		change(args)
		return args
	}
	for name, tc := range map[string]struct {
		change func(map[string]any)
		split  bool
		want   string
	}{
		"no priority":               {change: func(a map[string]any) { delete(a, "priority") }, want: "priority"},
		"an unknown priority":       {change: func(a map[string]any) { a["priority"] = "urgent" }, want: "priority"},
		"work that was not offered": {change: func(a map[string]any) { a["depends_on"] = []string{"w9"} }, want: "w9"},
		"too many parts": {change: func(a map[string]any) {
			a["parts"] = []any{part("1"), part("2"), part("3"), part("4"), part("5"), part("6")}
		}, split: true, want: "at most 5"},
		"parts where none may be":  {change: func(a map[string]any) { a["parts"] = []any{part("1"), part("2")} }, want: "may not be split"},
		"a part after a later one": {change: func(a map[string]any) { a["parts"] = []any{part("1", 2), part("2")} }, split: true, want: "earlier"},
		"a part after itself":      {change: func(a map[string]any) { a["parts"] = []any{part("1", 1), part("2")} }, split: true, want: "earlier"},
		"a title of two lines":     {change: func(a map[string]any) { a["parts"] = []any{part("1\n2"), part("2")} }, split: true, want: "one line"},
		"a part that says nothing": {change: func(a map[string]any) { a["parts"] = []any{map[string]any{"title": "t"}, part("2")} }, split: true, want: "description"},
	} {
		_, problem := parseTriage(mustJSON(t, valid(tc.change)), TriageJob{Split: tc.split, Open: []string{"w1"}})

		if !strings.Contains(problem, tc.want) {
			t.Errorf("%s: %q does not say %q", name, problem, tc.want)
		}
	}
}

func TestOnePartIsNoSplitButMayBeLeftOver(t *testing.T) {
	one := mustJSON(t, map[string]any{"priority": "low", "parts": []any{part("all")}})

	got, problem := parseTriage(one, TriageJob{Split: true})
	if problem != "" || got.Parts != nil {
		t.Errorf("a split into one part: %+v %q", got.Parts, problem)
	}
	left, problem := parseTriage(one, TriageJob{Remaining: true, Split: true})
	if problem != "" || len(left.Parts) != 1 {
		t.Errorf("one part left over: %+v %q", left.Parts, problem)
	}
	none, problem := parseTriage(`{"parts":[]}`, TriageJob{Remaining: true})
	if problem != "" || len(none.Parts) != 0 {
		t.Errorf("nothing left over: %+v %q", none, problem)
	}
	if _, problem := parseTriage(`{}`, TriageJob{Remaining: true}); problem == "" {
		t.Error("no list is not an empty one")
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
