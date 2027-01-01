package agent

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

var asks = turn(1, call("ask_human", map[string]string{"question": " A or B? ", "progress": "Found it."}))

// asker keeps what it is asked, after answering with its problems.
type asker struct {
	problems []string
	err      error
	asked    []Question
}

func (a *asker) ask(_ context.Context, question Question) (string, error) {
	a.asked = append(a.asked, question)
	if len(a.asked) <= len(a.problems) {
		return a.problems[len(a.asked)-1], nil
	}
	return "", a.err
}

func runAsking(model *fakeModel, ask Ask, limits Limits) (Outcome, error) {
	job := Job{Workspace: &fakeWorkspace{}, Dir: "repo", Limits: limits, Ask: ask,
		Verify: func(context.Context, Outcome) (string, error) { return "", errors.New("verified a question") }}
	a := New(model, testContextTokens, job)
	a.retryDelay = time.Millisecond
	return a.Run(context.Background(), "the issue text")
}

func TestAQuestionEndsTheRun(t *testing.T) {
	model, a := &fakeModel{replies: []llm.Response{asks}}, &asker{}

	outcome, err := runAsking(model, a.ask, testLimits)

	want := Question{Text: "A or B?", Progress: "Found it."}
	if err != nil || outcome.Question == nil || *outcome.Question != want || outcome.Steps != 1 || outcome.Tokens != 1 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	if len(a.asked) != 1 || a.asked[0] != want {
		t.Errorf("asked = %+v", a.asked)
	}
	if system := model.seen[0][0].Content; !strings.Contains(system, "Call ask_human") {
		t.Errorf("system = %q", system)
	}
}

func TestAQuestionThatIsNotTakenGoesBackToTheModel(t *testing.T) {
	model, a := &fakeModel{replies: []llm.Response{asks}}, &asker{problems: []string{"undo that first"}}

	outcome, err := runAsking(model, a.ask, testLimits)

	if err != nil || outcome.Question == nil || len(a.asked) != 2 || model.last() != "undo that first" {
		t.Errorf("outcome = %+v, err = %v, asked %d times, last = %q", outcome, err, len(a.asked), model.last())
	}

	broken := errors.New("broken")
	if _, err := runAsking(&fakeModel{replies: []llm.Response{asks}}, (&asker{err: broken}).ask, testLimits); !errors.Is(err, broken) {
		t.Errorf("err = %v", err)
	}
}

func TestQuestionsThatAreNotValid(t *testing.T) {
	for name, arguments := range map[string]any{
		"not JSON":      "{",
		"no question":   map[string]string{"progress": "x"},
		"no progress":   map[string]string{"question": "x", "progress": " "},
		"long question": map[string]string{"question": strings.Repeat("x", maxQuestionRunes+1), "progress": "x"},
		"long progress": map[string]string{"question": "x", "progress": strings.Repeat("x", maxProgressRunes+1)},
	} {
		model, a := &fakeModel{replies: []llm.Response{turn(1, call("ask_human", arguments)), asks}}, &asker{}
		if _, err := runAsking(model, a.ask, testLimits); err != nil || len(a.asked) != 1 || !strings.HasPrefix(model.last(), "error: ") {
			t.Errorf("%s: err = %v, asked = %d, last = %q", name, err, len(a.asked), model.last())
		}
	}
}

// A person would answer for nothing.
func TestNothingIsAskedWhenTheWorkCouldNotGoOn(t *testing.T) {
	for want, limits := range map[error]Limits{
		ErrStepLimit:  {Steps: 1, Tokens: 100, Duration: time.Minute},
		ErrTokenLimit: {Steps: 10, Tokens: 1, Duration: time.Minute},
	} {
		a := &asker{}
		if _, err := runAsking(&fakeModel{replies: []llm.Response{asks}}, a.ask, limits); !errors.Is(err, want) || len(a.asked) != 0 {
			t.Errorf("err = %v, want %v, asked = %+v", err, want, a.asked)
		}
		c, _ := fakeClaude(t, "asks", &fakeWorkspace{}, limits)
		c.ask = a.ask
		if _, err := c.Run(context.Background(), "x"); !errors.Is(err, want) || len(a.asked) != 0 {
			t.Errorf("claude: err = %v, want %v, asked = %+v", err, want, a.asked)
		}
	}
}

// The reply that asks reports most of its tokens after the call.
func TestClaudeDoesNotAskWithItsLastTokens(t *testing.T) {
	c, _ := fakeClaude(t, "asks", &fakeWorkspace{}, Limits{Steps: 10, Tokens: 20, Duration: time.Minute})
	c.ask = (&asker{}).ask
	if outcome, err := c.Run(context.Background(), "x"); !errors.Is(err, ErrTokenLimit) || outcome.Question != nil {
		t.Errorf("outcome = %+v, err = %v", outcome, err)
	}
}

func TestTheToolIsNotThereWithoutSomebodyToAsk(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{asks, done}}
	outcome, err := run(t, model, &fakeWorkspace{}, testLimits)

	if err != nil || outcome.Question != nil || model.last() != "error: there is no such tool" {
		t.Errorf("outcome = %+v, err = %v, last = %q", outcome, err, model.last())
	}
	if system := model.seen[0][0].Content; strings.Contains(system, "ask_human") || !strings.Contains(system, "Nobody can answer") {
		t.Errorf("system = %q", system)
	}
}

func TestClaudeAsks(t *testing.T) {
	a := &asker{}
	c, dir := fakeClaude(t, "asks", &fakeWorkspace{}, testLimits)
	c.ask = a.ask

	outcome, err := c.Run(context.Background(), "the issue text")

	if err != nil || outcome.Question == nil || outcome.Question.Text != "A or B?" || outcome.Steps != 1 || outcome.Tokens != 35 {
		t.Fatalf("outcome = %+v, err = %v", outcome, err)
	}
	if got := readFile(t, filepath.Join(dir, "tools")); got != "ask_human finish read_file run_command write_file" {
		t.Errorf("tools = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "args")); !strings.Contains(got, "mcp__agent__ask_human") {
		t.Errorf("args = %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "system")); got != systemMessage("", true) {
		t.Errorf("system = %q", got)
	}
}
