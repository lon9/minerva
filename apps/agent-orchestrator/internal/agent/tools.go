package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

const (
	toolRun    = "run_command"
	toolRead   = "read_file"
	toolWrite  = "write_file"
	toolFinish = "finish"
	toolAsk    = "ask_human"
)

const (
	// What of a file is shown to the model. History is sent again with every step, so what a
	// tool returns is what the run costs.
	maxFileBytesShown = 32 << 10
	maxTitleRunes     = 200
	maxSummaryRunes   = 8000
	maxQuestionRunes  = 4000
	maxProgressRunes  = 8000
	// maxWorkspaceFailures in a row ends the run: the workspace is not coming back.
	// What the model got wrong, such as a path that does not exist, is not counted.
	maxWorkspaceFailures = 5
)

var tools = []llm.Tool{
	llm.NewTool(toolRun,
		"Runs a shell command in the repository's root directory and returns its exit code and output. Long output is cut in the middle.",
		json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout_seconds":{"type":"integer","description":"default 120, at most 600"}},"required":["command"]}`)),
	llm.NewTool(toolRead,
		"Reads a text file of the repository. A large file is cut: use run_command with sed -n to read a part.",
		json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"relative to the repository root"}},"required":["path"]}`)),
	llm.NewTool(toolWrite,
		"Writes a whole file of the repository, creating its directories.",
		json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"relative to the repository root"},"content":{"type":"string"}},"required":["path","content"]}`)),
	llm.NewTool(toolFinish,
		"Declares the work done. The repository's checks may run then; if one fails, its output is returned and the work goes on. title and summary describe the change for the pull request.",
		json.RawMessage(`{"type":"object","properties":{"title":{"type":"string","description":"one line"},"summary":{"type":"string"}},"required":["title","summary"]}`)),
}

// askTool is offered only to a job that has an Ask.
var askTool = llm.NewTool(toolAsk,
	"Asks the person who gave you the issue, and ends this session. The answer comes later, perhaps after days, in a new session that has the repository as you leave it and your progress notes, but not this conversation. Only the files of the working tree and the commits of the current branch are kept, no stash.",
	json.RawMessage(`{"type":"object","properties":{"question":{"type":"string","description":"everything you need to know, for a reader who has not seen the code: what is open, the choices and what each would lead to, and which one you suggest"},"progress":{"type":"string","description":"notes for the next session: what you found out, what is done and what is left"}},"required":["question","progress"]}`))

// toolbox carries out the tools in one workspace.
type toolbox struct {
	workspace Workspace
	dir       string
	verify    Verify
	ask       Ask
	reader    Reader
	plan      bool
	// refactoring says that a plan may propose those too.
	refactoring bool
	triage      *TriageJob
	log         *slog.Logger
	retryDelay  time.Duration
	// failures counts calls in a row that the workspace itself failed.
	failures int
}

func newToolbox(job Job) toolbox {
	return toolbox{workspace: job.Workspace, dir: job.Dir, verify: job.Verify, ask: job.Ask, reader: job.Reader, plan: job.Plan, refactoring: job.Refactoring, triage: job.Triage, log: job.log(), retryDelay: defaultRetryDelay}
}

// offered are the tools the model is given.
func (t *toolbox) offered() []llm.Tool {
	return t.role().tools
}

// ends says whether the tool ends the run if its call is accepted.
func (t *toolbox) ends(name string) bool {
	return t.delivers(name) || name == toolAsk && t.reader == nil && t.ask != nil
}

// delivers says whether the tool hands over what the run was for. It is accepted past the token limit, which
// the reply that calls it has already used.
func (t *toolbox) delivers(name string) bool {
	return name == t.role().delivers
}

// system is the system prompt of the job, with what the repository's owners tell agents.
func (t *toolbox) system(instructions string) string {
	return t.role().system(instructions)
}

// reminder is what a model is told that answered without calling a tool.
func (t *toolbox) reminder() string {
	return t.role().reminder
}

// end carries out a tool that ends the run. problem is what the model is told if it does not. noRoom,
// if set, is the limit that leaves nothing for the work after an answer: then a question would cost a
// person's time for nothing.
func (t *toolbox) end(ctx context.Context, name, arguments string, noRoom error) (outcome Outcome, problem string, err error) {
	return t.role().end(ctx, t, name, arguments, noRoom)
}

// finish reads and verifies the outcome the model declares. problem is what the model is told if
// the work is not accepted.
func (t *toolbox) finish(ctx context.Context, arguments string) (outcome Outcome, problem string, err error) {
	outcome, problem = parseFinish(arguments)
	if problem != "" {
		return Outcome{}, "error: " + problem, nil
	}
	if t.verify != nil {
		problem, err = t.verify(ctx, outcome)
		outcome.rejected = problem != "" && err == nil
		if errors.Is(err, ErrUnchanged) {
			err = nil
		}
	}
	return outcome, problem, err
}

// use carries out one call. The text goes back to the model, mistakes of its own included; an
// error ends the run.
func (t *toolbox) use(ctx context.Context, call llm.ToolCall) (string, error) {
	if t.reader != nil {
		return t.read(ctx, call)
	}
	var args struct {
		Command        string  `json:"command"`
		TimeoutSeconds int     `json:"timeout_seconds"`
		Path           string  `json:"path"`
		Content        *string `json:"content"`
	}
	switch call.Function.Name {
	case toolRun, toolRead, toolWrite:
	default:
		return "error: there is no such tool", nil
	}
	if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
		return "error: the arguments are not valid: " + err.Error(), nil
	}
	if call.Function.Name == toolRun {
		if strings.TrimSpace(args.Command) == "" {
			return "error: command is required", nil
		}
		return t.runCommand(ctx, args.Command, args.TimeoutSeconds)
	}

	file, ok := t.repositoryPath(args.Path)
	if !ok {
		return "error: path must name a file inside the repository, relative to its root", nil
	}
	if call.Function.Name == toolRead {
		content, err := t.workspace.ReadFile(ctx, file)
		if err != nil {
			return t.failed(ctx, err, true)
		}
		t.failures = 0
		return shownFile(content), nil
	}
	if args.Content == nil {
		return "error: content is required", nil
	}
	if err := t.workspace.WriteFile(ctx, file, []byte(*args.Content)); err != nil {
		return t.failed(ctx, err, true)
	}
	t.failures = 0
	return fmt.Sprintf("wrote %d bytes", len(*args.Content)), nil
}

// repositoryPath keeps the file tools inside the repository. It is no security boundary: commands
// reach the whole workspace anyway.
func (t *toolbox) repositoryPath(name string) (string, bool) {
	cleaned := path.Clean(name)
	if name == "" || path.IsAbs(cleaned) || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return path.Join(t.dir, cleaned), true
}

// failed decides whether the model is told about a failed workspace call or the run ends.
// onFile says that the call named a file of the model's choosing, so that what is not found, or
// cannot be done, is about the file and not about the workspace.
func (t *toolbox) failed(ctx context.Context, err error, onFile bool) (string, error) {
	recoverable, workspaces := false, false
	switch status.Code(err) {
	case codes.InvalidArgument:
		recoverable = true
	case codes.ResourceExhausted, codes.FailedPrecondition:
		recoverable, workspaces = true, !onFile
	case codes.Unavailable, codes.Aborted, codes.DeadlineExceeded:
		recoverable, workspaces = ctx.Err() == nil, true
	case codes.NotFound:
		recoverable = onFile
	}
	if workspaces {
		t.failures++
	}
	if !recoverable || t.failures >= maxWorkspaceFailures {
		return "", fmt.Errorf("use the workspace: %w", errors.Join(err, ctx.Err()))
	}
	return "error: " + status.Convert(err).Message(), nil
}

func shownFile(content []byte) string {
	if !utf8.Valid(content) {
		return fmt.Sprintf("not a text file (%d bytes)", len(content))
	}
	if len(content) <= maxFileBytesShown {
		return string(content)
	}
	return strings.ToValidUTF8(string(content[:maxFileBytesShown]), "") +
		fmt.Sprintf("\n[cut: the file has %d bytes; read the rest with run_command and sed -n]", len(content))
}

// parseFinish reads the arguments of finish. problem says what the model has to correct.
func parseFinish(arguments string) (outcome Outcome, problem string) {
	var args struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		return Outcome{}, "the arguments are not valid: " + err.Error()
	}
	title, summary := strings.TrimSpace(args.Title), strings.TrimSpace(args.Summary)
	switch {
	case title == "" || strings.ContainsAny(title, "\r\n"):
		return Outcome{}, "title must be one line"
	case utf8.RuneCountInString(title) > maxTitleRunes:
		return Outcome{}, fmt.Sprintf("title may have at most %d characters", maxTitleRunes)
	case utf8.RuneCountInString(summary) > maxSummaryRunes:
		return Outcome{}, fmt.Sprintf("summary may have at most %d characters", maxSummaryRunes)
	}
	return Outcome{Title: title, Summary: summary}, ""
}

// parseQuestion reads the arguments of ask_human. problem says what the model has to correct.
func parseQuestion(arguments string) (question Question, problem string) {
	var args struct {
		Question string `json:"question"`
		Progress string `json:"progress"`
	}
	if err := json.Unmarshal([]byte(arguments), &args); err != nil {
		return Question{}, "the arguments are not valid: " + err.Error()
	}
	question = Question{Text: strings.TrimSpace(args.Question), Progress: strings.TrimSpace(args.Progress)}
	switch {
	case question.Text == "" || question.Progress == "":
		return Question{}, "question and progress are required"
	case utf8.RuneCountInString(question.Text) > maxQuestionRunes:
		return Question{}, fmt.Sprintf("question may have at most %d characters", maxQuestionRunes)
	case utf8.RuneCountInString(question.Progress) > maxProgressRunes:
		return Question{}, fmt.Sprintf("progress may have at most %d characters", maxProgressRunes)
	}
	return question, ""
}
