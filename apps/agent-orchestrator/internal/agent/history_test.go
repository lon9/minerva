package agent

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

// smallContext is a model's limit that a few results of 1000 bytes pass.
const smallContext = 2000

func readsFiles(total int, names ...string) llm.Response {
	calls := make([]llm.ToolCall, len(names))
	for i, name := range names {
		calls[i] = call("read_file", map[string]string{"path": name})
		calls[i].ID = name
	}
	return turn(total, calls...)
}

func filesOf(size int, names ...string) *fakeWorkspace {
	files := map[string][]byte{}
	for _, name := range names {
		files["repo/"+name] = []byte(name + strings.Repeat("x", size))
	}
	return &fakeWorkspace{files: files}
}

// results are the tool results of a request, by the id of the call.
func results(messages []llm.Message) map[string]string {
	found := map[string]string{}
	for _, m := range messages {
		if m.Role == llm.RoleTool {
			found[m.ToolCallID] = m.Content
		}
	}
	return found
}

// checkPairs fails unless every call is answered by exactly one result, in the order of the calls.
func checkPairs(t *testing.T, messages []llm.Message) {
	t.Helper()
	var waiting []string
	for _, m := range messages {
		if m.Role == llm.RoleTool {
			if len(waiting) == 0 || m.ToolCallID != waiting[0] {
				t.Fatalf("result of %q, waiting for %v", m.ToolCallID, waiting)
			}
			waiting = waiting[1:]
			continue
		}
		if len(waiting) != 0 {
			t.Fatalf("calls %v have no result", waiting)
		}
		for _, c := range m.ToolCalls {
			waiting = append(waiting, c.ID)
		}
	}
}

func runWithContext(t *testing.T, model Model, contextTokens int, workspace *fakeWorkspace, job Job) (Outcome, error) {
	t.Helper()
	job.Workspace, job.Dir = workspace, "repo"
	job.Limits = Limits{Steps: 20, Tokens: 1_000_000, Duration: testLimits.Duration}
	return New(model, contextTokens, job).Run(context.Background(), "the issue text")
}

func TestOldResultsAreLeftOutBeforeTheConversationPassesTheModelsLimit(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{
		readsFiles(100, "a"), readsFiles(700, "b"), readsFiles(1400, "c", "d"), done,
	}}

	if _, err := runWithContext(t, model, smallContext, filesOf(1000, "a", "b", "c", "d"), Job{}); err != nil {
		t.Fatal(err)
	}

	sent := model.seen[len(model.seen)-1]
	got := results(sent)
	if !strings.HasPrefix(got["a"], "[left out") || !strings.HasPrefix(got["b"], "[left out") {
		t.Errorf("the oldest results are still there: %.20q, %.20q", got["a"], got["b"])
	}
	// The model has not seen these yet.
	if !strings.HasPrefix(got["c"], "cx") || !strings.HasPrefix(got["d"], "dx") {
		t.Errorf("the results of the last step were left out: %.20q, %.20q", got["c"], got["d"])
	}
	if sent[0].Role != llm.RoleSystem || sent[0].Content != model.seen[0][0].Content || sent[1].Content != "the issue text" {
		t.Errorf("the system message or the issue changed")
	}
	checkPairs(t, sent)
	// What was sent before is not rewritten in place.
	if before := results(model.seen[1]); !strings.HasPrefix(before["a"], "ax") {
		t.Errorf("an earlier request changed: %.20q", before["a"])
	}
}

func TestNothingIsLeftOutBelowTheModelsLimit(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{readsFiles(100, "a"), readsFiles(700, "b"), done}}

	if _, err := runWithContext(t, model, 100_000, filesOf(1000, "a", "b"), Job{}); err != nil {
		t.Fatal(err)
	}

	for id, content := range results(model.seen[2]) {
		if strings.HasPrefix(content, "[left out") {
			t.Errorf("%s was left out", id)
		}
	}
}

// A cache of the provider holds the start of a conversation, so it changes seldom.
func TestWhatWasSentStaysTheSameUntilTheLimitIsNearAgain(t *testing.T) {
	model := &fakeModel{replies: []llm.Response{
		readsFiles(100, "a"), readsFiles(700, "b"), readsFiles(1400, "c"), readsFiles(500, "d"), done,
	}}

	if _, err := runWithContext(t, model, smallContext, filesOf(1000, "a", "b", "c", "d"), Job{}); err != nil {
		t.Fatal(err)
	}

	trimmed, next := model.seen[3], model.seen[4]
	same := func(a, b llm.Message) bool { return a.Content == b.Content && a.ToolCallID == b.ToolCallID }
	if !slices.EqualFunc(trimmed, next[:len(trimmed)], same) {
		t.Errorf("the start of the conversation changed while there was room")
	}
}

func TestTheOnlyReplyToFinishIsNotLeftOut(t *testing.T) {
	problem := "the check failed: " + strings.Repeat("y", 2000)
	refused := false
	verify := func(context.Context, Outcome) (string, error) {
		if refused {
			return "", nil
		}
		refused = true
		return problem, nil
	}
	finish := turn(300, call("finish", map[string]string{"title": "Fix it", "summary": "Done."}))
	model := &fakeModel{replies: []llm.Response{finish, readsFiles(900, "a"), readsFiles(1600, "b"), done}}

	if _, err := runWithContext(t, model, smallContext, filesOf(1000, "a", "b"), Job{Verify: verify}); err != nil {
		t.Fatal(err)
	}

	got := results(model.seen[len(model.seen)-1])
	if got["id-finish"] != problem {
		t.Errorf("what the model has to correct was left out: %.40q", got["id-finish"])
	}
	if !strings.HasPrefix(got["a"], "[left out") {
		t.Errorf("the older result is still there")
	}
}

// failingChecks refuses finish once for every problem and then accepts it.
func failingChecks(problems ...string) Verify {
	return func(context.Context, Outcome) (string, error) {
		if len(problems) == 0 {
			return "", nil
		}
		problem := problems[0]
		problems = problems[1:]
		return problem, nil
	}
}

func finishes(total int, id string) llm.Response {
	c := call("finish", map[string]string{"title": "Fix it", "summary": "Done."})
	c.ID = id
	return turn(total, c)
}

func TestEarlierRepliesToFinishAreLeftOut(t *testing.T) {
	first, second := "first: "+strings.Repeat("y", 2000), "second: "+strings.Repeat("z", 2000)
	model := &fakeModel{replies: []llm.Response{finishes(100, "f1"), finishes(800, "f2"), finishes(1700, "f3")}}

	if _, err := runWithContext(t, model, smallContext, filesOf(0), Job{Verify: failingChecks(first, second)}); err != nil {
		t.Fatal(err)
	}

	sent := model.seen[2]
	got := results(sent)
	if got["f1"] != leftOutReply {
		t.Errorf("the earlier reply is still there: %.40q", got["f1"])
	}
	if got["f2"] != second {
		t.Errorf("what the model has to correct was left out: %.40q", got["f2"])
	}
	if sent[0].Content != model.seen[0][0].Content || sent[1].Content != "the issue text" {
		t.Errorf("the system message or the issue changed")
	}
	checkPairs(t, sent)
	if before := results(model.seen[1]); before["f1"] != first {
		t.Errorf("an earlier request changed: %.40q", before["f1"])
	}
}

// Arguments that cannot be read say nothing about the work, which was not looked at.
func TestAReplyAboutTheArgumentsOfFinishDoesNotTakeThePlaceOfWhatWasWrong(t *testing.T) {
	problem := "the check failed: " + strings.Repeat("y", 2000)
	for name, arguments := range map[string]string{"no title": `{"summary":"Done."}`, "not JSON": `{`} {
		t.Run(name, func(t *testing.T) {
			unread := call("finish", nil)
			unread.ID, unread.Function.Arguments = "f2", arguments
			model := &fakeModel{replies: []llm.Response{finishes(100, "f1"), turn(1700, unread), done}}

			if _, err := runWithContext(t, model, smallContext, filesOf(0), Job{Verify: failingChecks(problem)}); err != nil {
				t.Fatal(err)
			}

			got := results(model.seen[2])
			if got["f1"] != problem || !strings.HasPrefix(got["f2"], "error: ") {
				t.Errorf("sent %.40q and %.40q", got["f1"], got["f2"])
			}
		})
	}
}

func TestAReplyThatNothingWasChangedDoesNotTakeThePlaceOfWhatWasWrong(t *testing.T) {
	problem := "the check failed: " + strings.Repeat("y", 2000)
	unchanged := "error: you have changed nothing"
	calls := 0
	verify := func(context.Context, Outcome) (string, error) {
		switch calls++; calls {
		case 1:
			return problem, nil
		case 2:
			return unchanged, ErrUnchanged
		}
		return "", nil
	}
	model := &fakeModel{replies: []llm.Response{finishes(100, "f1"), finishes(1700, "f2"), done}}

	if _, err := runWithContext(t, model, smallContext, filesOf(0), Job{Verify: verify}); err != nil {
		t.Fatal(err)
	}

	got := results(model.seen[2])
	if got["f1"] != problem || got["f2"] != unchanged {
		t.Errorf("sent %.40q and %.40q", got["f1"], got["f2"])
	}
}

func TestTheLatestReplyToFinishStaysWhenLaterResultsAreLeftOut(t *testing.T) {
	problem := "the check failed: " + strings.Repeat("y", 1000)
	model := &fakeModel{replies: []llm.Response{
		finishes(100, "f1"), readsFiles(500, "a"), readsFiles(1400, "b"), readsFiles(1600, "c"), done,
	}}

	if _, err := runWithContext(t, model, smallContext, filesOf(1000, "a", "b", "c"), Job{Verify: failingChecks(problem)}); err != nil {
		t.Fatal(err)
	}

	got := results(model.seen[len(model.seen)-1])
	if got["f1"] != problem {
		t.Errorf("the latest reply to finish was left out: %.40q", got["f1"])
	}
	if got["a"] != leftOut || got["b"] != leftOut {
		t.Errorf("the older results are still there: %.20q, %.20q", got["a"], got["b"])
	}
}

// A reply to finish can be left out only once there is a later one, so it may join after results that came
// after it. It still goes before them.
func TestWhatCanBeLeftOutGoesOldestFirst(t *testing.T) {
	long := strings.Repeat("y", 4000)
	var talk conversation
	step := func(id string, add func(callID, content string)) {
		talk.reply(llm.Message{Role: llm.RoleAssistant}, 100)
		add(id, long)
	}
	step("f1", talk.finishReply)
	step("a", talk.result)
	step("f2", talk.finishReply)
	// Room is made by leaving one of them out.
	talk.reply(llm.Message{Role: llm.RoleAssistant}, 1600)

	left := talk.fit(smallContext)

	got := results(talk.messages)
	if left != 1 || got["f1"] != leftOutReply || got["a"] != long || got["f2"] != long {
		t.Errorf("left out %d: %.20q, %.20q, %.20q", left, got["f1"], got["a"], got["f2"])
	}
}

// refuses answers once with a call and then refuses the conversation.
type refuses struct {
	err   error
	asked int
}

func (r *refuses) Complete(context.Context, []llm.Message, []llm.Tool) (llm.Response, error) {
	r.asked++
	if r.asked == 1 {
		return readsFiles(100, "a"), nil
	}
	return llm.Response{}, r.err
}

func TestAConversationTheModelRefusesSaysHowLargeItWas(t *testing.T) {
	for name, refusal := range map[string]error{"too long": llm.ErrContextLimit, "refused for no known reason": llm.ErrRejected} {
		t.Run(name, func(t *testing.T) {
			model := &refuses{err: refusal}

			_, err := runWithContext(t, model, smallContext, filesOf(1000, "a"), Job{})

			if !errors.Is(err, refusal) || !strings.Contains(err.Error(), "LLM_CONTEXT_TOKENS is 2000") || model.asked != 2 {
				t.Errorf("asked %d times, err = %v", model.asked, err)
			}
		})
	}
}
