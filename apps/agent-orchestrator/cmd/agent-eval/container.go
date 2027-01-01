package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

const (
	// maxKeptBytes bounds what is kept of each stream of a command. The agent reads less.
	maxKeptBytes = 8 << 20
	// killGrace is how long a command that ran out of time may take to stop.
	killGrace = 5 * time.Second
)

// container is a running container as the agent's workspace. It stands in for a minerva Workspace,
// so that an evaluation needs no platform.
type container struct {
	// docker is the docker program.
	docker string
	id     string

	mu       sync.Mutex
	commands []*command
}

// command is one started command. Its fields are guarded by mu until done is closed.
type command struct {
	mu             sync.Mutex
	stdout, stderr []byte
	done           chan struct{}
	exitCode       int32
	timedOut       bool
}

// stream collects one stream of a command.
type stream struct {
	command *command
	data    *[]byte
}

func (s stream) Write(p []byte) (int, error) {
	s.command.mu.Lock()
	defer s.command.mu.Unlock()
	*s.data = append(*s.data, p[:min(len(p), maxKeptBytes-len(*s.data))]...)
	return len(p), nil
}

func (c *container) exec(ctx context.Context, argv ...string) *exec.Cmd {
	return exec.CommandContext(ctx, c.docker, append([]string{"exec", "-i", c.id}, argv...)...)
}

// Start implements agent.Workspace.
func (c *container) Start(ctx context.Context, argv []string, timeout time.Duration) (string, error) {
	limited := append([]string{"timeout", "-k", seconds(killGrace), seconds(timeout)}, argv...)
	run := &command{done: make(chan struct{})}
	cmd := c.exec(ctx, limited...)
	cmd.Stdout, cmd.Stderr = stream{run, &run.stdout}, stream{run, &run.stderr}
	cmd.WaitDelay = killGrace
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return "", grpcstatus.Errorf(codes.Internal, "start the command: %v", err)
	}
	go func() {
		defer close(run.done)
		_ = cmd.Wait()
		run.exitCode = int32(cmd.ProcessState.ExitCode())
		// Decided by the time that passed, as the platform does: the exit code of a command that
		// timeout(1) had to kill is not the one of a command it could stop.
		run.timedOut = run.exitCode != 0 && time.Since(start) >= timeout
	}()

	c.mu.Lock()
	defer c.mu.Unlock()
	c.commands = append(c.commands, run)
	return strconv.Itoa(len(c.commands) - 1), nil
}

// Output implements agent.Workspace.
func (c *container) Output(ctx context.Context, id string, stdout, stderr int64, wait time.Duration) (*workspacev1.GetExecResponse, error) {
	c.mu.Lock()
	i, err := strconv.Atoi(id)
	if err != nil || i < 0 || i >= len(c.commands) {
		c.mu.Unlock()
		return nil, grpcstatus.Error(codes.NotFound, "no such command")
	}
	run := c.commands[i]
	c.mu.Unlock()

	out := &workspacev1.GetExecResponse{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS}}
	select {
	case <-ctx.Done():
		return nil, grpcstatus.FromContextError(ctx.Err()).Err()
	case <-time.After(wait):
	case <-run.done:
		out.Status.Phase, out.ExitCode = commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, &run.exitCode
		if run.timedOut {
			out.Status.Phase = commonv1.ResourcePhase_RESOURCE_PHASE_FAILED
		}
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	out.Stdout, out.StdoutNextOffset = from(run.stdout, stdout)
	out.Stderr, out.StderrNextOffset = from(run.stderr, stderr)
	return out, nil
}

func from(data []byte, offset int64) (string, int64) {
	return string(data[min(max(offset, 0), int64(len(data))):]), int64(len(data))
}

// ReadFile implements agent.Workspace.
func (c *container) ReadFile(ctx context.Context, name string) ([]byte, error) {
	cmd := c.exec(ctx, "cat", "--", "./"+name)
	content, err := cmd.Output()
	return content, fileError(ctx, err)
}

// WriteFile implements agent.Workspace.
func (c *container) WriteFile(ctx context.Context, name string, content []byte) error {
	name = "./" + name
	cmd := c.exec(ctx, "sh", "-c", `mkdir -p -- "$1" && cat > "$2"`, "sh", path.Dir(name), name)
	cmd.Stdin = bytes.NewReader(content)
	_, err := cmd.Output()
	return fileError(ctx, err)
}

// fileError says, as the platform does, that the file could not be used: the model can correct
// that. docker's own failures have the exit codes from 125.
func fileError(ctx context.Context, err error) error {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() < 125:
		return grpcstatus.Error(codes.NotFound, strings.TrimSpace(string(exit.Stderr)))
	}
	return grpcstatus.Error(codes.Internal, fmt.Sprintf("use the container: %v", err))
}

func seconds(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + "s" }
