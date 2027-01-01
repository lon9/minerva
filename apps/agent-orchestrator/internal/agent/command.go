package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
	"github.com/lon9/minerva/sdk/go/status"
)

const (
	defaultCommandTimeout = 2 * time.Minute
	maxCommandTimeout     = 10 * time.Minute
	// outputWait is how long one read waits for the command to end.
	outputWait = 30 * time.Second
	// outputAttempts is how often one read is tried.
	outputAttempts    = 5
	defaultRetryDelay = time.Second
	// settleTime is how long after its time limit a command's end may be reported.
	settleTime = 30 * time.Second
	// maxReadBytes bounds what is fetched of one command's output.
	maxReadBytes = 4 << 20
	// What of each stream is shown to the model: the start, and more of the end, where errors are.
	outputHeadBytes = 4 << 10
	outputTailBytes = 8 << 10
)

// commandScript runs the model's line in the repository. The directory and the line are
// parameters: neither is ever part of the script.
const commandScript = `cd -- "$1" && exec sh -c "$2"`

// runCommand starts the command and follows it to its end.
func (t *toolbox) runCommand(ctx context.Context, line string, timeoutSeconds int) (string, error) {
	timeout := commandTimeout(ctx, timeoutSeconds)
	// Never repeated: a second start would run the command twice.
	execID, err := t.workspace.Start(ctx, inRepository(t.dir, line), timeout)
	if err != nil {
		return t.failed(ctx, err, false)
	}

	end, err := follow(ctx, t.workspace, execID, t.retryDelay, maxReadBytes)
	if err != nil {
		return t.failed(ctx, err, false)
	}
	var state string
	switch {
	case end.ExitCode != nil:
		state = fmt.Sprintf("exit code: %d", *end.ExitCode)
	case end.TimedOut:
		state = fmt.Sprintf("timed out after %s", timeout)
	case end.unread:
		state = "the output is too long and was not followed to the end; redirect it to a file and read a part"
	default:
		state = "ended without an exit code"
	}
	t.failures = 0
	return state + "\n" + end.Output(), nil
}

// CommandResult is how a command ended.
type CommandResult struct {
	// ExitCode is nil if the command did not end by itself.
	ExitCode *int32
	TimedOut bool

	unread         bool
	stdout, stderr clipped
}

// Output is what the command printed, cut in the middle. The workspace wrote it: it is not trusted.
func (r CommandResult) Output() string {
	return fmt.Sprintf("stdout:\n%s\nstderr:\n%s", r.stdout.String(), r.stderr.String())
}

// RunInRepository runs a shell line in the repository at dir and follows it to its end, however
// much it prints. It does not rely on the workspace to keep the time limit.
func RunInRepository(ctx context.Context, workspace Workspace, dir, line string, timeout time.Duration) (CommandResult, error) {
	execID, err := workspace.Start(ctx, inRepository(dir, line), timeout)
	if err != nil {
		return CommandResult{}, err
	}
	limited, cancel := context.WithTimeout(ctx, timeout+settleTime)
	defer cancel()
	result, err := follow(limited, workspace, execID, defaultRetryDelay, 0)
	if err == nil {
		err = limited.Err()
	}
	if err != nil && ctx.Err() == nil && limited.Err() != nil {
		return CommandResult{TimedOut: true}, nil
	}
	return result, err
}

func inRepository(dir, line string) []string {
	return []string{"sh", "-c", commandScript, "sh", "./" + dir, line}
}

// follow reads a started command's output until the command ends or, if maxBytes is not 0, that
// much has been read.
func follow(ctx context.Context, workspace Workspace, execID string, retryDelay time.Duration, maxBytes int) (CommandResult, error) {
	var result CommandResult
	var stdoutOffset, stderrOffset int64
	for read := 0; ; {
		if err := ctx.Err(); err != nil {
			return CommandResult{}, err
		}
		out, err := output(ctx, workspace, execID, stdoutOffset, stderrOffset, retryDelay)
		if err != nil {
			return CommandResult{}, err
		}
		result.stdout.add(out.GetStdout())
		result.stderr.add(out.GetStderr())
		read += len(out.GetStdout()) + len(out.GetStderr())
		stdoutOffset, stderrOffset = out.GetStdoutNextOffset(), out.GetStderrNextOffset()

		if status.Settled(out.GetStatus()) && !out.GetMoreOutput() {
			result.TimedOut = status.Failed(out.GetStatus())
			if !result.TimedOut {
				result.ExitCode = out.ExitCode
			}
			return result, nil
		}
		if maxBytes > 0 && read >= maxBytes {
			result.unread = true
			return result, nil
		}
	}
}

// commandTimeout is what the model asked for, within the bounds and what is left of the run.
func commandTimeout(ctx context.Context, seconds int) time.Duration {
	timeout := defaultCommandTimeout
	if seconds > 0 {
		// Bounded before the conversion, which a huge number would overflow.
		timeout = time.Duration(min(seconds, int(maxCommandTimeout/time.Second))) * time.Second
	}
	if deadline, ok := ctx.Deadline(); ok {
		timeout = min(timeout, time.Until(deadline))
	}
	return max(timeout.Truncate(time.Second), time.Second)
}

// output reads once. Reading changes nothing, so a passing failure is tried again.
func output(ctx context.Context, workspace Workspace, execID string, stdoutOffset, stderrOffset int64, retryDelay time.Duration) (*workspacev1.GetExecResponse, error) {
	for attempt := 1; ; attempt++ {
		out, err := workspace.Output(ctx, execID, stdoutOffset, stderrOffset, outputWait)
		switch grpcstatus.Code(err) {
		case codes.Unavailable, codes.Aborted, codes.DeadlineExceeded:
		default:
			return out, err
		}
		if attempt == outputAttempts {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(retryDelay):
		}
	}
}

// clipped keeps the start and the end of a stream.
type clipped struct {
	head, tail string
	total      int
}

func (c *clipped) add(s string) {
	c.total += len(s)
	if room := outputHeadBytes - len(c.head); room > 0 {
		n := min(room, len(s))
		c.head, s = c.head+s[:n], s[n:]
	}
	if len(s) > outputTailBytes {
		s = s[len(s)-outputTailBytes:]
	}
	tail := c.tail + s
	// A copy, so that the chunk the tail was cut from can be freed.
	c.tail = strings.Clone(tail[max(len(tail)-outputTailBytes, 0):])
}

func (c *clipped) String() string {
	left := c.total - len(c.head) - len(c.tail)
	if left <= 0 {
		return strings.ToValidUTF8(c.head+c.tail, "")
	}
	return fmt.Sprintf("%s\n[%d bytes left out]\n%s",
		strings.ToValidUTF8(c.head, ""), left, strings.ToValidUTF8(c.tail, ""))
}
