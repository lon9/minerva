package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/confine"
)

// Why the claude program ended a run.
var (
	ErrNotFinished = errors.New("claude stopped without calling finish")
	ErrUsageLimit  = errors.New("the usage limit of the Claude account was reached")
)

const (
	// defaultFinishGrace is how long the end of the reply that called finish is waited for: it
	// says how many tokens the reply used.
	defaultFinishGrace = 2 * time.Second
	// claudeWaitDelay is how long the killed program's children may keep its output open.
	claudeWaitDelay = 5 * time.Second
	// maxStderrBytes bounds what is reported of the program's errors, and keptStderrBytes what is
	// kept until the credential has been removed.
	maxStderrBytes  = 2 << 10
	keptStderrBytes = 64 << 10
	// toolCallGrace is added to the run's time limit for the time limit of one tool call, so that
	// the program does not give up first: finishing runs the repository's checks.
	toolCallGrace = 5 * time.Minute
	// checkTimeout is ample for a program that prints its version.
	checkTimeout = time.Minute
)

// issueHeading keeps the program from taking an issue that starts with a slash for one of its own
// commands.
const issueHeading = "The issue to work on:\n\n"

// ClaudeOptions says which claude program is run and how.
type ClaudeOptions struct {
	// Program is the path or name of the program.
	Program string
	Model   string
	// CredentialName is the environment variable the program reads Credential from. It is the only
	// credential the program gets.
	CredentialName string
	Credential     string
}

// Claude is the engine that runs the claude program. The program runs beside the Application, but
// all its own tools are off: the model has only the tools of this package, which it is given over
// MCP and which act in the workspace. Should it still read a file for the model, it finds none of
// the Application's: it is confined to its own directory and processes.
type Claude struct {
	toolbox
	options     ClaudeOptions
	job         Job
	finishGrace time.Duration
	// extraEnvironment is for tests.
	extraEnvironment []string
	extraPaths       []string
	unconfined       bool
}

// CheckClaude says whether the program can be run, confined, on this system, and its version.
func CheckClaude(ctx context.Context, program string) (string, error) {
	dir, err := os.MkdirTemp("", "claude-check-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd, err := confine.Command(ctx, confine.Spec{Program: program, Dir: dir}, "--version")
	if err != nil {
		return "", err
	}
	cmd.Dir, cmd.Env = dir, []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "TMPDIR=" + dir, "DISABLE_AUTOUPDATER=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("run %s confined: %w: %s", program, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// NewClaude returns a Claude for the job.
func NewClaude(options ClaudeOptions, job Job) *Claude {
	return &Claude{toolbox: newToolbox(job), options: options, job: job, finishGrace: defaultFinishGrace}
}

// Run implements Engine. It returns when the program and everything it started have ended.
func (c *Claude) Run(ctx context.Context, issue string) (Outcome, error) {
	return within(ctx, c.job.Limits.Duration, func(ctx context.Context) (Outcome, error) { return c.run(ctx, issue) })
}

func (c *Claude) run(ctx context.Context, issue string) (Outcome, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	dir, err := os.MkdirTemp("", "claude-")
	if err != nil {
		return Outcome{}, err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			slog.Warn("remove the directory of claude", "error", err)
		}
	}()

	session := &claudeSession{tools: &c.toolbox, job: c.job, limits: c.job.Limits, stop: stop, finishGrace: c.finishGrace, redact: c.redact}
	server, err := serveTools(ctx, session)
	if err != nil {
		return Outcome{}, err
	}
	defer server.close()
	cmd, err := c.command(ctx, dir, server)
	if err != nil {
		return Outcome{}, err
	}
	var stderr tailBuffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(issueHeading+issue), &lines{each: session.event, stop: stop}, &stderr

	if err := cmd.Start(); err != nil {
		return Outcome{}, fmt.Errorf("start claude: %w", err)
	}
	waitErr := cmd.Wait()
	// The group may outlive the program, whether that was stopped or ended by itself.
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	if waitErr != nil {
		waitErr = fmt.Errorf("claude: %w: %s", waitErr, c.errorText(&stderr))
	}
	cause := context.Cause(ctx)
	// A tool that is still running must not touch the workspace after this returns.
	stop(nil)
	session.waitForTools()
	return session.result(cause, waitErr)
}

// redact removes the credential. It is applied before a text is cut, so that no part is left.
func (c *Claude) redact(text string) string {
	if c.options.Credential == "" {
		return text
	}
	return strings.ReplaceAll(text, c.options.Credential, "[redacted]")
}

// errorText is the end of what the program wrote to its standard error.
func (c *Claude) errorText(stderr *tailBuffer) string {
	text := c.redact(string(stderr.data))
	return strings.TrimSpace(strings.ToValidUTF8(text[max(len(text)-maxStderrBytes, 0):], ""))
}

// command is the program with its working directory, settings and environment in dir. What is
// secret or comes from outside is on no command line: the issue goes to its standard input, the
// password of the tools and the repository's instructions into files.
func (c *Claude) command(ctx context.Context, dir string, server *toolServer) (*exec.Cmd, error) {
	settings, work := filepath.Join(dir, "settings"), filepath.Join(dir, "work")
	for _, made := range []string{settings, work} {
		if err := os.Mkdir(made, 0o700); err != nil {
			return nil, err
		}
	}
	mcpConfig, err := json.Marshal(map[string]any{"mcpServers": map[string]any{toolServerName: map[string]any{
		"type": "http", "url": server.url, "headers": map[string]string{"Authorization": server.authorization},
		"timeout": (c.job.Limits.Duration + toolCallGrace).Milliseconds(),
	}}})
	if err != nil {
		return nil, err
	}
	mcpFile, systemFile := filepath.Join(dir, "mcp.json"), filepath.Join(dir, "system.txt")
	for file, content := range map[string][]byte{mcpFile: mcpConfig, systemFile: []byte(c.system(c.job.Instructions))} {
		if err := os.WriteFile(file, content, 0o600); err != nil {
			return nil, err
		}
	}

	offered := c.offered()
	allowed := make([]string, len(offered))
	for i, tool := range offered {
		allowed[i] = toolNamePrefix + tool.Function.Name
	}
	cmd, err := c.program(ctx, dir, "-p", "--verbose",
		"--output-format", "stream-json", "--include-partial-messages",
		"--model", c.options.Model, "--system-prompt-file", systemFile,
		// None of its own tools, nobody's settings, and only the tools given here.
		"--tools", "", "--mcp-config", mcpFile, "--strict-mcp-config",
		"--allowedTools", strings.Join(allowed, ","), "--permission-mode", "dontAsk",
		"--setting-sources", "", "--disable-slash-commands", "--no-session-persistence")
	if err != nil {
		return nil, err
	}
	cmd.Dir = work
	// Only what it needs: the Application's own environment holds other credentials.
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + settings,
		"TMPDIR=" + dir,
		"CLAUDE_CONFIG_DIR=" + settings,
		c.options.CredentialName + "=" + c.options.Credential,
		// The program reads a file named after an @ in the issue and sends it to the model, whatever
		// --tools says. Those are files of the Application's container.
		"CLAUDE_CODE_DISABLE_ATTACHMENTS=1",
		// Requests that the stream does not report would not count towards the limits.
		"CLAUDE_CODE_DISABLE_NONSTREAMING_FALLBACK=1",
		"DISABLE_AUTO_COMPACT=1",
		"DISABLE_AUTOUPDATER=1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1",
		// The tools are few and always needed, and a command may say nothing for minutes.
		"ENABLE_TOOL_SEARCH=false",
		"CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT=0",
	}
	cmd.Env = append(cmd.Env, c.extraEnvironment...)
	// A group of its own, so that what it starts is stopped with it.
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = claudeWaitDelay
	return cmd, nil
}

// program is the claude program with its arguments, confined to dir.
func (c *Claude) program(ctx context.Context, dir string, args ...string) (*exec.Cmd, error) {
	if c.unconfined {
		cmd := exec.CommandContext(ctx, c.options.Program, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{}
		return cmd, nil
	}
	return confine.Command(ctx, confine.Spec{Program: c.options.Program, Dir: dir, Show: c.extraPaths}, args...)
}

// tailBuffer keeps the end of what is written to it.
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	b.data = bytes.Clone(b.data[max(len(b.data)-keptStderrBytes, 0):])
	return len(p), nil
}
