package agent

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

type fakeReader struct{ files map[string]string }

func (r fakeReader) Files(context.Context, string) ([]string, error) { return []string{"a.go"}, nil }

func (r fakeReader) File(_ context.Context, name string) ([]byte, error) {
	content, ok := r.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(content), nil
}

func (r fakeReader) Search(context.Context, string, string) (string, error) { return "a.go:1:x\n", nil }

func (r fakeReader) Diff(context.Context, string) (string, error) { return "+x\n", nil }

func submit(findings any) llm.ToolCall {
	return call("submit_review", map[string]any{"findings": findings})
}

var oneFinding = []map[string]any{{"severity": "major", "file": "a.go", "line": 3, "problem": "It panics."}}

func review(model *fakeModel, job Job) (Outcome, error) {
	job.Reader, job.Limits = fakeReader{files: map[string]string{"a.go": "one\ntwo\nthree\n"}}, testLimits
	return New(model, testContextTokens, job).Run(context.Background(), "the issue text")
}

func TestAReviewReadsAndReportsAndDoesNothingElse(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{
		turn(5, command("rm -rf /"), call("write_file", map[string]string{"path": "a.go", "content": "x"}),
			call("finish", map[string]string{"title": "t"}), call("ask_human", map[string]string{"question": "q", "progress": "p"})),
		turn(5, call("read_file", map[string]any{"path": "a.go", "start_line": 2}), call("read_file", map[string]string{"path": "../b"})),
		turn(5, submit(oneFinding)),
	}}
	workspace := &fakeWorkspace{}

	// Even a job that has a workspace, a Verify and an Ask does nothing with them.
	outcome, err := review(model, Job{
		Workspace: workspace,
		Verify:    func(context.Context, Outcome) (string, error) { return "", errors.New("verified a review") },
		Ask:       func(context.Context, Question) (string, error) { return "", errors.New("asked") },
	})

	want := &Report{Findings: []Finding{{Severity: SeverityMajor, File: "a.go", Line: 3, Problem: "It panics."}}}
	if err != nil || !reflect.DeepEqual(outcome.Review, want) || outcome.Steps != 3 || outcome.Tokens != 15 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	if len(workspace.commands) != 0 || len(workspace.written) != 0 {
		t.Errorf("a review ran %v and wrote %v", workspace.commands, workspace.written)
	}
	var results []string
	for _, message := range model.seen[len(model.seen)-1] {
		if message.Role == llm.RoleTool {
			results = append(results, message.Content)
		}
	}
	for i, want := range []string{"no such tool", "no such tool", "no such tool", "no such tool", "two\nthree\n", "inside the repository"} {
		if i >= len(results) || !strings.Contains(results[i], want) {
			t.Errorf("result %d of %q lacks %q", i, results, want)
		}
	}
	if system := model.seen[0][0].Content; !strings.Contains(system, "reviewing a change") || strings.Contains(system, "call finish") {
		t.Errorf("system = %q", system)
	}
}

func TestAReportThatIsNotUnderstoodIsNone(t *testing.T) {
	for name, arguments := range map[string]any{
		"no list":          map[string]any{},
		"null":             map[string]any{"findings": nil},
		"not a list":       map[string]any{"findings": "none"},
		"unknown severity": map[string]any{"findings": []map[string]any{{"severity": "high", "file": "a", "problem": "p"}}},
		"no file":          map[string]any{"findings": []map[string]any{{"severity": "minor", "problem": "p"}}},
		"no problem":       map[string]any{"findings": []map[string]any{{"severity": "minor", "file": "a"}}},
		"too long":         map[string]any{"findings": []map[string]any{{"severity": "minor", "file": "a", "problem": strings.Repeat("x", maxProblemRunes+1)}}},
		"too many":         map[string]any{"findings": make([]map[string]any, maxFindings+1)},
	} {
		model := &fakeModel{replies: []llm.Response{turn(1, call("submit_review", arguments))}}

		outcome, err := review(model, Job{})

		if !errors.Is(err, ErrStepLimit) || outcome.Review != nil {
			t.Errorf("%s: outcome = %+v, err = %v", name, outcome, err)
		}
	}
}

func TestAReviewMayReportPastTheTokenLimit(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(testLimits.Tokens+1, submit([]any{}))}}

	outcome, err := review(model, Job{})

	if err != nil || outcome.Review == nil || len(outcome.Review.Findings) != 0 {
		t.Errorf("outcome = %+v, err = %v", outcome, err)
	}
}

// What a review used is gone for the one who wrote the change too.
func TestWhatWasUsedElsewhereCountsTowardsTheLimits(t *testing.T) {
	for name, tc := range map[string]struct {
		steps, tokens int
		want          error
	}{
		"steps":  {steps: 8, want: ErrStepLimit},
		"tokens": {tokens: 990, want: ErrTokenLimit},
	} {
		used := false
		model := &fakeModel{replies: []llm.Response{turn(5, call("finish", map[string]string{"title": "t", "summary": "s"}))}}
		a := New(model, testContextTokens, Job{
			Workspace: &fakeWorkspace{}, Dir: "repo", Limits: testLimits,
			// As a review does, which runs within the first finish.
			Verify: func(context.Context, Outcome) (string, error) {
				used = true
				return "not yet", nil
			},
			Elsewhere: func() (int, int) {
				if used {
					return tc.steps, tc.tokens + 5
				}
				return 0, 0
			},
		})

		_, err := a.Run(context.Background(), "x")

		if !errors.Is(err, tc.want) || len(model.seen) > 2 {
			t.Errorf("%s: err = %v after %d requests", name, err, len(model.seen))
		}
	}
}

func TestClaudeReviewsWithTheReadingToolsOnly(t *testing.T) {
	limits := Limits{Steps: 10, Tokens: 1000, Duration: time.Minute}
	c, dir := fakeClaude(t, "reviews", nil, limits)
	c = NewClaude(c.options, Job{Reader: fakeReader{}, Limits: limits})
	c.finishGrace, c.unconfined = 200*time.Millisecond, true

	outcome, err := c.Run(context.Background(), "the change")

	if err != nil || outcome.Review == nil || len(outcome.Review.Findings) != 1 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	if got := readFile(t, filepath.Join(dir, "tools")); got != "list_files read_diff read_file search submit_review" {
		t.Errorf("tools = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "args")); !strings.Contains(got, "mcp__agent__submit_review") || strings.Contains(got, "run_command") {
		t.Errorf("args = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "system")); !strings.Contains(got, "reviewing a change") {
		t.Errorf("system = %q", got)
	}
}

type brokenReader struct{ fakeReader }

func (brokenReader) Search(context.Context, string, string) (string, error) {
	return "", errors.New("git: fatal: /tmp/sentinel-path of the Application")
}

// What the Application's side says about itself does not go to the model's provider.
func TestAReaderThatFailsSaysNothingOfTheApplication(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(1, call("search", map[string]string{"text": "x"})), turn(1, submit([]any{}))}}
	job := Job{Reader: brokenReader{}, Limits: testLimits}

	if _, err := New(model, testContextTokens, job).Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}

	if told := model.last(); strings.Contains(told, "sentinel") || !strings.HasPrefix(told, "error: ") {
		t.Errorf("told = %q", told)
	}
}

// A large change is read in parts, the lines that were removed too.
func TestAReviewReadsAChangeFromALineOn(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{turn(1, call("read_diff", map[string]any{"start_line": 2})), turn(1, submit([]any{}))}}
	job := Job{Reader: diffReader{}, Limits: testLimits}

	if _, err := New(model, testContextTokens, job).Run(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}

	if told := model.last(); told != "-gone\n+new\n" {
		t.Errorf("told = %q", told)
	}
}

type diffReader struct{ fakeReader }

func (diffReader) Diff(context.Context, string) (string, error) { return "@@\n-gone\n+new\n", nil }

// A path out of the repository is the model's words: git would repeat it into the log.
func TestAReviewAsksTheReaderForNoPathOutOfTheRepository(t *testing.T) {
	for name, arguments := range map[string]map[string]string{
		"read_diff":  {"path": "/etc/passwd"},
		"search":     {"text": "x", "directory": "../x"},
		"list_files": {"directory": "a/../../x"},
	} {
		model := &fakeModel{replies: []llm.Response{turn(1, call(name, arguments)), turn(1, submit([]any{}))}}

		if _, err := review(model, Job{}); err != nil {
			t.Fatal(err)
		}

		if told := model.last(); !strings.Contains(told, "inside the repository") {
			t.Errorf("%s: told = %q", name, told)
		}
	}
}
