package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// DefaultExecTimeout and MaxExecTimeout keep one command inside the request timeout MCP
	// clients apply by default.
	DefaultExecTimeout = 30 * time.Second
	MaxExecTimeout     = 45 * time.Second
	// execGrace is how long after the command's own limit the stream is given to end.
	execGrace = 10 * time.Second

	// MaxOutputBytes bounds stdout and stderr each: what is returned goes into an LLM's context.
	MaxOutputBytes = 256 << 10
	// MaxFileBytes bounds one WriteFile or ReadFile.
	MaxFileBytes = 4 << 20

	maxCommandArgs  = 256
	maxCommandBytes = 64 << 10
	maxPathLength   = 512

	// exitNotAFile is what readScript exits with for a path that is not a regular file.
	exitNotAFile = 66
)

// The scripts take the path and the size as positional parameters: neither is ever part of the
// script text. The size and hash of what was written are read back, because exec's stdin can end
// early and still report success.
const (
	writeScript = `case "$1" in */*) mkdir -p -- "${1%/*}" || exit 1;; esac
head -c "$2" > "$1" && wc -c < "$1" && sha256sum < "$1"`
	readScript = `[ -f "$1" ] || exit 66
sha256sum < "$1" >&2 && head -c "$2" "$1"`
)

// Executor runs a command in the Pod of a workspace, in the workload cluster ctx is routed to. A
// command that ran and exited non-zero is its exit code and no error.
type Executor interface {
	Exec(ctx context.Context, namespace, pod string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (exitCode int, err error)
}

// ExecInput is an ExecCommand request.
type ExecInput struct {
	ProjectID     string
	EnvironmentID string
	WorkspaceID   string
	Command       []string
	// Timeout is DefaultExecTimeout when zero.
	Timeout time.Duration
}

// ExecResult is what a command did. ExitCode is nil when it was cut off.
type ExecResult struct {
	ExitCode        *int
	Stdout          string
	Stderr          string
	StdoutTruncated bool
	StderrTruncated bool
	TimedOut        bool
}

// ExecCommand runs in.Command under timeout: ending the request does not stop a command in the
// container, so the container has to.
func (s *Service) ExecCommand(ctx context.Context, in ExecInput) (ExecResult, error) {
	var none ExecResult
	timeout := in.Timeout
	if timeout == 0 {
		timeout = DefaultExecTimeout
	}
	if timeout < time.Second || timeout > MaxExecTimeout {
		return none, invalidArgument("timeout_seconds must be between 1 and %d", int(MaxExecTimeout.Seconds()))
	}
	if err := validateCommand(in.Command); err != nil {
		return none, err
	}
	ws, err := s.available(ctx, in.ProjectID, in.EnvironmentID, in.WorkspaceID)
	if err != nil {
		return none, err
	}
	stdout, stderr := newLimitedBuffer(MaxOutputBytes), newLimitedBuffer(MaxOutputBytes)
	code, timedOut, err := s.run(ctx, ws, timeout, in.Command, nil, stdout, stderr)
	if err != nil {
		return none, err
	}
	res := ExecResult{TimedOut: timedOut}
	res.Stdout, res.StdoutTruncated = stdout.text()
	res.Stderr, res.StderrTruncated = stderr.text()
	if !timedOut {
		res.ExitCode = &code
	}
	return res, nil
}

// run executes argv in ws under timeout. timedOut is decided by the time that passed, not by the
// exit code, which timeout(1) reports differently from one image to another.
func (s *Service) run(ctx context.Context, ws *paasv1beta1.Workspace, timeout time.Duration, argv []string, stdin io.Reader, stdout, stderr io.Writer) (code int, timedOut bool, err error) {
	wrapped := append([]string{"timeout", "-s", "KILL", strconv.Itoa(int(timeout.Seconds()))}, argv...)
	runCtx, cancel := context.WithTimeout(ctx, timeout+execGrace)
	defer cancel()
	start := s.now()
	code, err = s.exec.Exec(runCtx, ws.Namespace, ws.Name, wrapped, stdin, stdout, stderr)
	if err != nil {
		// The stream outlived the command's limit: something still holds its output.
		if ctx.Err() == nil && errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("workspace: exec in %s: %w", ws.Name, err)
	}
	return code, code != 0 && s.now().Sub(start) >= timeout, nil
}

// available returns the workspace if commands can run in it now.
func (s *Service) available(ctx context.Context, projectID, environmentID, id string) (*paasv1beta1.Workspace, error) {
	ws, err := s.GetWorkspace(ctx, projectID, environmentID, id)
	if err != nil {
		return nil, err
	}
	switch {
	case !ws.DeletionTimestamp.IsZero() || !ws.Spec.ExpireTime.After(s.now()):
		return nil, fmt.Errorf("%w: it has expired or is being deleted", ErrNotReady)
	case ws.Status.Phase != paasv1beta1.WorkspacePhaseReady:
		st := statusToProto(ws)
		return nil, fmt.Errorf("%w: %s: %s", ErrNotReady, st.GetReason(), st.GetMessage())
	}
	return ws, nil
}

func validateCommand(command []string) error {
	if len(command) == 0 || command[0] == "" {
		return invalidArgument("command must name a program")
	}
	size := 0
	for _, arg := range command {
		if strings.ContainsRune(arg, 0) {
			return invalidArgument("command must not contain NUL")
		}
		size += len(arg)
	}
	if len(command) > maxCommandArgs || size > maxCommandBytes {
		return invalidArgument("command may have at most %d arguments of %d bytes in total; put long input in a file", maxCommandArgs, maxCommandBytes)
	}
	return nil
}

// cleanPath accepts a path below the working directory. This keeps a mistake inside the working
// directory; it is not a boundary, since a command can reach whatever the container can.
func cleanPath(p string) (string, error) {
	if p == "" || len(p) > maxPathLength || strings.ContainsRune(p, 0) || path.IsAbs(p) || strings.HasSuffix(p, "/") {
		return "", invalidArgument("path must be a file path relative to /workspace of at most %d bytes", maxPathLength)
	}
	cleaned := path.Clean(p)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", invalidArgument("path must stay below /workspace")
	}
	return cleaned, nil
}

// File is a file's content with what identifies it.
type File struct {
	Path    string
	Content []byte
	SHA256  string
}

// WriteFile replaces the file at filePath with content and checks what arrived.
func (s *Service) WriteFile(ctx context.Context, projectID, environmentID, id, filePath string, content []byte) (File, error) {
	var none File
	cleaned, err := cleanPath(filePath)
	if err != nil {
		return none, err
	}
	if len(content) > MaxFileBytes {
		return none, invalidArgument("a file may be at most %d bytes", MaxFileBytes)
	}
	ws, err := s.available(ctx, projectID, environmentID, id)
	if err != nil {
		return none, err
	}
	sum := sha256.Sum256(content)
	want := hex.EncodeToString(sum[:])
	stdout, stderr := newLimitedBuffer(1024), newLimitedBuffer(1024)
	// "./" keeps a path that starts with "-" from being read as an option.
	argv := []string{"sh", "-c", writeScript, "sh", "./" + cleaned, strconv.Itoa(len(content))}
	code, timedOut, err := s.run(ctx, ws, MaxExecTimeout, argv, strings.NewReader(string(content)), stdout, stderr)
	if err != nil {
		return none, err
	}
	if timedOut || code != 0 {
		return none, fileError(stderr, timedOut)
	}
	out, _ := stdout.text()
	fields := strings.Fields(out)
	if len(fields) < 2 || fields[0] != strconv.Itoa(len(content)) || fields[1] != want {
		return none, ErrTransfer
	}
	return File{Path: cleaned, Content: content, SHA256: want}, nil
}

// ReadFile returns the file at filePath.
func (s *Service) ReadFile(ctx context.Context, projectID, environmentID, id, filePath string) (File, error) {
	var none File
	cleaned, err := cleanPath(filePath)
	if err != nil {
		return none, err
	}
	ws, err := s.available(ctx, projectID, environmentID, id)
	if err != nil {
		return none, err
	}
	stdout, stderr := newLimitedBuffer(MaxFileBytes), newLimitedBuffer(1024)
	argv := []string{"sh", "-c", readScript, "sh", "./" + cleaned, strconv.Itoa(MaxFileBytes + 1)}
	code, timedOut, err := s.run(ctx, ws, MaxExecTimeout, argv, nil, stdout, stderr)
	if err != nil {
		return none, err
	}
	if !timedOut && code == exitNotAFile {
		return none, ErrFileNotFound
	}
	if timedOut || code != 0 {
		return none, fileError(stderr, timedOut)
	}
	content, truncated := stdout.bytes()
	if truncated {
		return none, ErrFileTooLarge
	}
	sum := sha256.Sum256(content)
	got := hex.EncodeToString(sum[:])
	if fields := strings.Fields(stderrText(stderr)); len(fields) == 0 || fields[0] != got {
		return none, ErrTransfer
	}
	return File{Path: cleaned, Content: content, SHA256: got}, nil
}

func stderrText(b *limitedBuffer) string {
	s, _ := b.text()
	return s
}

func fileError(stderr *limitedBuffer, timedOut bool) error {
	if timedOut {
		return fmt.Errorf("%w: timed out", ErrFileOperation)
	}
	return fmt.Errorf("%w: %s", ErrFileOperation, strings.TrimSpace(stderrText(stderr)))
}

// limitedBuffer keeps the first limit bytes and drops the rest, so the command is never blocked on
// its output. The stream may still be writing when an abandoned exec returns.
type limitedBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       []byte
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer { return &limitedBuffer{limit: limit} }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	keep := min(len(p), b.limit-len(b.buf))
	b.buf = append(b.buf, p[:keep]...)
	b.truncated = b.truncated || keep < len(p)
	return len(p), nil
}

func (b *limitedBuffer) bytes() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...), b.truncated
}

// text is the buffer as a proto string: bytes that are not UTF-8 are replaced.
func (b *limitedBuffer) text() (string, bool) {
	raw, truncated := b.bytes()
	return strings.ToValidUTF8(string(raw), "�"), truncated
}
