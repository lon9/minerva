package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/fault"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
)

const (
	// maxEventBytes bounds one line of the program's output. A line can hold a whole tool call.
	maxEventBytes = 16 << 20
	// maxFailureRunes bounds what is reported of the program's own account of a failure.
	maxFailureRunes = 500
	// syntheticModel is the model named in messages the program writes itself.
	syntheticModel = "<synthetic>"
)

// errFinished stops the program once the model has finished.
var errFinished = errors.New("the model finished")

// claudeSession follows one run of the program: what its output says was used, and the tools it
// calls. The output and the calls arrive side by side.
type claudeSession struct {
	job         Job
	limits      Limits
	finishGrace time.Duration
	// stop ends the program. Only the first cause counts.
	stop   context.CancelCauseFunc
	redact func(string) string

	// toolMu lets one tool run at a time and guards tools.
	toolMu sync.Mutex
	tools  *toolbox

	mu sync.Mutex
	// steps counts the replies that were begun. earlier is what the replies before the current one
	// used, and current what this one has used so far.
	steps   int
	earlier int
	// replyID is the id of the current reply.
	replyID string
	current claudeUsage
	// reportedSteps and reportedTokens are what the job was told.
	reportedSteps, reportedTokens int
	// replied says that the current reply is complete, and called which tools it asked for.
	replied bool
	called  []string
	outcome *Outcome
	// failure is why the program says it failed.
	failure string
}

// claudeUsage is what one reply used. Cached input counts like any other.
type claudeUsage struct {
	Input       int `json:"input_tokens"`
	CacheWrites int `json:"cache_creation_input_tokens"`
	CacheReads  int `json:"cache_read_input_tokens"`
	Output      int `json:"output_tokens"`
}

func (u claudeUsage) total() int { return u.Input + u.CacheWrites + u.CacheReads + u.Output }

// atLeast joins two reports about one reply: the later one may leave out what has not changed.
func (u claudeUsage) atLeast(v claudeUsage) claudeUsage {
	return claudeUsage{
		Input:       max(u.Input, v.Input),
		CacheWrites: max(u.CacheWrites, v.CacheWrites),
		CacheReads:  max(u.CacheReads, v.CacheReads),
		Output:      max(u.Output, v.Output),
	}
}

// claudeEvent is what is read of one line of stream-json.
type claudeEvent struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	// Message is a part of a reply, in a line of the type assistant.
	Message struct {
		ID    string `json:"id"`
		Model string `json:"model"`
	} `json:"message"`
	// Event is the API's own event, in a line of the type stream_event.
	Event struct {
		Type    string `json:"type"`
		Message struct {
			ID    string      `json:"id"`
			Usage claudeUsage `json:"usage"`
		} `json:"message"`
		ContentBlock struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"content_block"`
		Usage claudeUsage `json:"usage"`
	} `json:"event"`
	// UsageLimit is set while the program waits for the account's limit to be lifted.
	UsageLimit json.RawMessage `json:"usage_limit"`
	IsError    bool            `json:"is_error"`
	Result     string          `json:"result"`
}

// event takes one line of output. A line that is not understood is passed over: a program whose
// usage cannot be read at all is refused when it finishes.
//
// The usage is taken from the API's events. The "assistant" lines repeat it for every part of a
// reply, with an output count that is not final.
func (s *claudeSession) event(line []byte) {
	var e claudeEvent
	if json.Unmarshal(line, &e) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch e.Type {
	case "stream_event":
		s.apiEvent(e)
	case "assistant":
		// A reply that the stream did not report is one that the limits do not cover. What the
		// program itself writes, such as an error, is no reply.
		if e.Message.ID != s.replyID && e.Message.Model != syntheticModel {
			s.stop(ErrNoUsage)
		}
	case "system":
		if e.Subtype == "api_retry" && len(e.UsageLimit) > 0 && string(e.UsageLimit) != "null" {
			s.stop(fault.Mark(ErrUsageLimit, fault.Temporary))
		}
	case "result":
		if e.IsError {
			runes := []rune(s.redact(e.Result))
			s.failure = "claude failed: " + string(runes[:min(len(runes), maxFailureRunes)])
		}
	}
}

// apiEvent is called with mu held.
func (s *claudeSession) apiEvent(e claudeEvent) {
	switch e.Event.Type {
	case "message_start":
		// The reply before was let past the limit for a finish that turned out not to be valid.
		if err := s.overLimit(); err != nil && s.outcome == nil {
			s.stop(err)
		}
		s.steps++
		s.earlier += s.current.total()
		s.current, s.called, s.replied, s.replyID = e.Event.Message.Usage, nil, false, e.Event.Message.ID
	case "content_block_start":
		if e.Event.ContentBlock.Type == "tool_use" {
			s.called = append(s.called, strings.TrimPrefix(e.Event.ContentBlock.Name, toolNamePrefix))
		}
	case "message_delta":
		s.current = s.current.atLeast(e.Event.Usage)
	case "message_stop":
		s.replied = true
		s.report()
		s.job.log().Info("agent step", "step", s.steps, "tools", knownNames(s.called), "tokens", s.tokens())
		if s.outcome != nil {
			s.stop(errFinished)
		} else if err := s.overLimit(); err != nil && !slices.ContainsFunc(s.called, s.tools.delivers) {
			s.stop(err)
		}
	}
}

// report tells the job what was used since the last time. It is called with mu held.
func (s *claudeSession) report() {
	steps, tokens := s.steps, s.tokens()
	s.job.used(steps-s.reportedSteps, tokens-s.reportedTokens)
	s.reportedSteps, s.reportedTokens = steps, tokens
}

func (s *claudeSession) tokens() int { return s.earlier + s.current.total() }

// overLimit says which limit leaves no room for another reply.
func (s *claudeSession) overLimit() error {
	steps, tokens := s.job.elsewhere()
	if s.tokens()+tokens >= s.limits.Tokens {
		return fmt.Errorf("%w (%d used)", ErrTokenLimit, s.tokens()+tokens)
	}
	if s.steps+steps >= s.limits.Steps {
		return fmt.Errorf("%w (%d steps)", ErrStepLimit, s.limits.Steps)
	}
	return nil
}

// call carries out one tool call of the program and returns what the model is told.
func (s *claudeSession) call(ctx context.Context, name, arguments string) string {
	s.toolMu.Lock()
	defer s.toolMu.Unlock()
	if s.ended(ctx) {
		return "error: the run has ended"
	}
	if s.tools.ends(name) {
		outcome, problem, err := s.tools.end(ctx, name, arguments, s.limitReached())
		if err != nil {
			s.stop(err)
			return "error: the run has ended"
		}
		if problem != "" {
			return problem
		}
		s.finish(outcome)
		return "finished"
	}
	if errors.Is(s.limitReached(), ErrTokenLimit) {
		return "error: " + ErrTokenLimit.Error()
	}
	result, err := s.tools.use(ctx, llm.ToolCall{Function: llm.FunctionCall{Name: name, Arguments: arguments}})
	if err != nil {
		s.stop(err)
		return "error: the run has ended"
	}
	return result
}

func (s *claudeSession) ended(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.outcome != nil || ctx.Err() != nil
}

func (s *claudeSession) limitReached() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overLimit()
}

// finish accepts the model's outcome and has the program stopped once the reply is complete.
func (s *claudeSession) finish(outcome Outcome) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.outcome = &outcome
	if s.replied {
		s.stop(errFinished)
		return
	}
	time.AfterFunc(s.finishGrace, func() { s.stop(errFinished) })
}

// waitForTools returns when no tool is running.
func (s *claudeSession) waitForTools() {
	s.toolMu.Lock()
	defer s.toolMu.Unlock()
}

// result is how the run ended. cause is why the program was stopped, if it was, and exit how it
// ended.
func (s *claudeSession) result(cause, exit error) (Outcome, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A reply that was cut off was paid for too.
	s.report()
	switch {
	case s.outcome != nil && s.tokens() == 0:
		return Outcome{}, ErrNoUsage
	case s.outcome != nil && s.outcome.Question != nil && s.overLimit() != nil:
		// What the reply used is known only after its call: nothing is left for the work after an answer.
		return Outcome{}, s.overLimit()
	case s.outcome != nil:
		outcome := *s.outcome
		outcome.Steps, outcome.Tokens = s.steps, s.tokens()
		return outcome, nil
	case cause != nil:
		return Outcome{}, cause
	case s.failure != "":
		return Outcome{}, fault.Mark(errors.New(s.failure), kindOfClaudeFailure(s.failure))
	case exit != nil:
		return Outcome{}, exit
	}
	return Outcome{}, ErrNotFinished
}

var (
	claudeCredentialFailure = regexp.MustCompile(`(?i)API Error: 40[13]\b|failed to authenticate|invalid api key|oauth token|/login`)
	claudeOutage            = regexp.MustCompile(`(?i)API Error: (429|5\d\d)\b|overloaded|connection error|unable to connect|(usage|session|weekly) limit|hit your .*limit`)
)

// kindOfClaudeFailure goes by the program's own words: it has no codes.
func kindOfClaudeFailure(text string) fault.Kind {
	switch {
	case claudeCredentialFailure.MatchString(text):
		return fault.Credential
	case claudeOutage.MatchString(text):
		return fault.Temporary
	}
	return fault.Permanent
}

// lines is a writer that hands on whole lines. It stops the program at one it cannot hold: without
// the output nothing is counted.
type lines struct {
	each func(line []byte)
	stop context.CancelCauseFunc
	rest []byte
}

func (l *lines) Write(p []byte) (int, error) {
	l.rest = append(l.rest, p...)
	for {
		end := bytes.IndexByte(l.rest, '\n')
		if end < 0 {
			break
		}
		l.each(l.rest[:end])
		l.rest = l.rest[end+1:]
	}
	if len(l.rest) > maxEventBytes {
		err := errors.New("a line of claude's output is too long")
		l.stop(err)
		return 0, err
	}
	return len(p), nil
}
