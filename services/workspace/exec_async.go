package workspace

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultStartTimeout and MaxStartTimeout bound a command started with StartExec. Nothing
	// waits on it, so the limit is not tied to a request timeout.
	DefaultStartTimeout = 10 * time.Minute
	MaxStartTimeout     = 2 * time.Hour
	// MaxExecWait is the longest GetExec waits for a command to end: it has to fit in one call.
	MaxExecWait = 30 * time.Second

	// execDir is where a started command keeps its output and exit status, in the workspace.
	execDir = "/tmp/.minerva/exec"
	// startSetupTimeout bounds the script that starts a command (it returns at once).
	startSetupTimeout = 20 * time.Second
	// execReadMargin is what a GetExec's exec may take beyond its wait.
	execReadMargin = 10 * time.Second
	// exitNoSuchExec is what the get script exits with for an exec_id it has no directory for.
	exitNoSuchExec = 66
)

var execIDPattern = regexp.MustCompile(`^ex-[0-9a-f]{12}$`)

// The scripts take the directory, the limit and the command as positional parameters: none of
// them is ever part of the script text.
//
// startScript runs the command detached in /workspace, its streams in files of the directory. The
// status file is written last, by renaming, so its existence means the output is complete. "c t"
// is the exit code and whether the time limit had passed (timeout(1)'s exit code is not telling).
const startScript = `d=$1; t=$2; shift 2
s=$(date +%s) || exit 1
mkdir -p -- "$d" && : > "$d/out" && : > "$d/err" || exit 1
MX_D=$d MX_T=$t MX_S=$s sh -c 'timeout -s KILL "$MX_T" "$@" >"$MX_D/out" 2>"$MX_D/err" </dev/null
c=$?; e=$(( $(date +%s) - MX_S )); o=0
[ "$c" -ne 0 ] && [ "$e" -ge "$MX_T" ] && o=1
echo "$c $o" >"$MX_D/status.tmp" && mv "$MX_D/status.tmp" "$MX_D/status"' sh "$@" >/dev/null 2>&1 </dev/null &`

// getScript waits for the status file up to $5 seconds, then prints one header line (status or
// "-", the sizes of both files, the lengths of what follows) and the two chunks. The status is
// read before the sizes: once it exists the files no longer grow.
const getScript = `d=$1; [ -d "$d" ] || exit 66
i=0; while [ ! -f "$d/status" ] && [ "$i" -lt "$5" ]; do sleep 1; i=$((i+1)); done
c=-; o=0; [ -f "$d/status" ] && read c o < "$d/status"
os=$(wc -c < "$d/out"); es=$(wc -c < "$d/err")
ol=$((os-$2)); [ "$ol" -lt 0 ] && ol=0; [ "$ol" -gt "$4" ] && ol=$4
el=$((es-$3)); [ "$el" -lt 0 ] && el=0; [ "$el" -gt "$4" ] && el=$4
echo "$c $o $os $es $ol $el"
[ "$ol" -gt 0 ] && { tail -c +$(($2+1)) "$d/out" | head -c "$ol"; }
[ "$el" -gt 0 ] && { tail -c +$(($3+1)) "$d/err" | head -c "$el"; }
exit 0`

// ExecState is where a command started by StartExec is.
type ExecState int

const (
	ExecRunning ExecState = iota + 1
	ExecExited
	ExecTimedOut
)

// StartExecInput is a StartExec request.
type StartExecInput struct {
	ProjectID     string
	EnvironmentID string
	WorkspaceID   string
	Command       []string
	// Timeout is DefaultStartTimeout when zero.
	Timeout time.Duration
}

// StartExec starts in.Command in the workspace and returns at once with an id for GetExec. The
// workspace holds the command's state, so nothing here is lost when workspace-admin restarts.
func (s *Service) StartExec(ctx context.Context, in StartExecInput) (string, error) {
	timeout := in.Timeout
	if timeout == 0 {
		timeout = DefaultStartTimeout
	}
	if timeout < time.Second || timeout > MaxStartTimeout {
		return "", invalidArgument("timeout_seconds must be between 1 and %d", int(MaxStartTimeout.Seconds()))
	}
	if err := validateCommand(in.Command); err != nil {
		return "", err
	}
	ws, err := s.available(ctx, in.ProjectID, in.EnvironmentID, in.WorkspaceID)
	if err != nil {
		return "", err
	}
	id, err := newExecID()
	if err != nil {
		return "", err
	}
	stderr := newLimitedBuffer(1024)
	argv := append([]string{"sh", "-c", startScript, "sh", execDir + "/" + id, strconv.Itoa(int(timeout.Seconds()))}, in.Command...)
	code, timedOut, err := s.run(ctx, ws, startSetupTimeout, argv, nil, newLimitedBuffer(1024), stderr)
	if err != nil {
		return "", err
	}
	if timedOut || code != 0 {
		return "", fmt.Errorf("%w: could not start the command: %s", ErrFileOperation, strings.TrimSpace(stderrText(stderr)))
	}
	return id, nil
}

func newExecID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("workspace: exec id: %w", err)
	}
	return "ex-" + hex.EncodeToString(b), nil
}

// GetExecInput is a GetExec request.
type GetExecInput struct {
	ProjectID     string
	EnvironmentID string
	WorkspaceID   string
	ExecID        string
	// StdoutOffset and StderrOffset are where in each stream to read from.
	StdoutOffset, StderrOffset int64
	// Wait is how long to wait for the command to end first.
	Wait time.Duration
}

// ExecStatus is a started command's state and the output read from the offsets. ExitCode is set
// only for ExecExited.
type ExecStatus struct {
	State                  ExecState
	ExitCode               *int
	Stdout, Stderr         string
	StdoutNext, StderrNext int64
	MoreOutput             bool
}

// GetExec reads the state of a command started by StartExec and its output from the offsets.
func (s *Service) GetExec(ctx context.Context, in GetExecInput) (ExecStatus, error) {
	var none ExecStatus
	if !execIDPattern.MatchString(in.ExecID) {
		return none, invalidArgument("exec_id must be one that StartExec returned")
	}
	if in.StdoutOffset < 0 || in.StderrOffset < 0 {
		return none, invalidArgument("offsets must not be negative")
	}
	if in.Wait < 0 || in.Wait > MaxExecWait {
		return none, invalidArgument("wait_seconds must be between 0 and %d", int(MaxExecWait.Seconds()))
	}
	ws, err := s.available(ctx, in.ProjectID, in.EnvironmentID, in.WorkspaceID)
	if err != nil {
		return none, err
	}
	stdout, stderr := newLimitedBuffer(2*MaxOutputBytes+256), newLimitedBuffer(1024)
	argv := []string{"sh", "-c", getScript, "sh", execDir + "/" + in.ExecID,
		strconv.FormatInt(in.StdoutOffset, 10), strconv.FormatInt(in.StderrOffset, 10),
		strconv.Itoa(MaxOutputBytes), strconv.Itoa(int(in.Wait.Seconds()))}
	code, timedOut, err := s.run(ctx, ws, in.Wait+execReadMargin, argv, nil, stdout, stderr)
	if err != nil {
		return none, err
	}
	if !timedOut && code == exitNoSuchExec {
		return none, ErrExecNotFound
	}
	if timedOut || code != 0 {
		return none, fmt.Errorf("%w: could not read the command: %s", ErrFileOperation, strings.TrimSpace(stderrText(stderr)))
	}
	raw, _ := stdout.bytes()
	return parseExecStatus(raw, in)
}

// parseExecStatus reads getScript's output: the header line and then the two chunks. A stream
// that ends before the chunks do is a transfer failure, which is safe to repeat.
func parseExecStatus(raw []byte, in GetExecInput) (ExecStatus, error) {
	var none ExecStatus
	line, body, ok := strings.Cut(string(raw), "\n")
	fields := strings.Fields(line)
	if !ok || len(fields) != 6 {
		return none, ErrTransfer
	}
	var n [4]int64
	for i := range n {
		v, err := strconv.ParseInt(fields[2+i], 10, 64)
		if err != nil || v < 0 {
			return none, ErrTransfer
		}
		n[i] = v
	}
	outSize, errSize, outLen, errLen := n[0], n[1], int(n[2]), int(n[3])
	if outLen > MaxOutputBytes || errLen > MaxOutputBytes || len(body) < outLen+errLen {
		return none, ErrTransfer
	}
	st := ExecStatus{State: ExecRunning}
	if fields[0] != "-" {
		code, err := strconv.Atoi(fields[0])
		if err != nil {
			return none, ErrTransfer
		}
		if fields[1] == "1" {
			st.State = ExecTimedOut
		} else {
			st.State, st.ExitCode = ExecExited, &code
		}
	}
	outChunk := []byte(body[:outLen])
	errChunk := []byte(body[outLen : outLen+errLen])
	if in.StdoutOffset+int64(len(outChunk)) < outSize {
		outChunk = trimPartialRune(outChunk)
	}
	if in.StderrOffset+int64(len(errChunk)) < errSize {
		errChunk = trimPartialRune(errChunk)
	}
	st.Stdout = strings.ToValidUTF8(string(outChunk), "�")
	st.Stderr = strings.ToValidUTF8(string(errChunk), "�")
	st.StdoutNext = in.StdoutOffset + int64(len(outChunk))
	st.StderrNext = in.StderrOffset + int64(len(errChunk))
	st.MoreOutput = st.StdoutNext < outSize || st.StderrNext < errSize
	return st, nil
}

// trimPartialRune drops a multi-byte character the chunk ends in the middle of, so the next read
// starts at its first byte.
func trimPartialRune(b []byte) []byte {
	for i := 1; i < utf8.UTFMax && i <= len(b); i++ {
		if utf8.RuneStart(b[len(b)-i]) {
			if !utf8.FullRune(b[len(b)-i:]) {
				return b[:len(b)-i]
			}
			break
		}
	}
	return b
}
