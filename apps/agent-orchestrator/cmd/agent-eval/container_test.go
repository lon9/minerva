package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/lon9/minerva/sdk/go/status"
)

// newContainer returns a container whose docker program runs the command here, in root.
func newContainer(t *testing.T) (*container, string) {
	t.Helper()
	root := t.TempDir()
	docker := filepath.Join(t.TempDir(), "docker")
	// docker exec -i ID COMMAND...
	script := "#!/bin/sh\n[ \"$1 $2 $3\" = 'exec -i box' ] || exit 99\nshift 3\ncd '" + root + "' && exec \"$@\"\n"
	if err := os.WriteFile(docker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return &container{docker: docker, id: "box"}, root
}

func TestContainerRunsACommandToItsEnd(t *testing.T) {
	c, _ := newContainer(t)
	ctx := context.Background()

	id, err := c.Start(ctx, []string{"sh", "-c", "echo one; echo two >&2; sleep 0.2; echo three; exit 3"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr string
	for {
		out, err := c.Output(ctx, id, int64(len(stdout)), int64(len(stderr)), 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		stdout, stderr = stdout+out.GetStdout(), stderr+out.GetStderr()
		if status.Settled(out.GetStatus()) && !out.GetMoreOutput() {
			if status.Failed(out.GetStatus()) || out.GetExitCode() != 3 {
				t.Errorf("status = %v, exit code = %d", out.GetStatus(), out.GetExitCode())
			}
			break
		}
	}
	if stdout != "one\nthree\n" || stderr != "two\n" {
		t.Errorf("stdout = %q, stderr = %q", stdout, stderr)
	}
}

func TestContainerReportsATimeout(t *testing.T) {
	c, _ := newContainer(t)
	id, err := c.Start(context.Background(), []string{"sleep", "30"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}

	out, err := c.Output(context.Background(), id, 0, 0, 20*time.Second)

	if err != nil || !status.Settled(out.GetStatus()) || !status.Failed(out.GetStatus()) {
		t.Errorf("status = %v, err = %v", out.GetStatus(), err)
	}
}

func TestContainerReportsATimeoutOfACommandThatHadToBeKilled(t *testing.T) {
	c, _ := newContainer(t)
	id, err := c.Start(context.Background(), []string{"sh", "-c", "trap '' TERM; sleep 30"}, time.Second)
	if err != nil {
		t.Fatal(err)
	}

	out, err := c.Output(context.Background(), id, 0, 0, 20*time.Second)

	if err != nil || !status.Settled(out.GetStatus()) || !status.Failed(out.GetStatus()) {
		t.Errorf("status = %v, exit code = %d, err = %v", out.GetStatus(), out.GetExitCode(), err)
	}
}

func TestContainerDoesNotReportAnEarlyKillAsATimeout(t *testing.T) {
	c, _ := newContainer(t)
	id, err := c.Start(context.Background(), []string{"sh", "-c", "exit 137"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	out, err := c.Output(context.Background(), id, 0, 0, 20*time.Second)

	if err != nil || !status.Settled(out.GetStatus()) || status.Failed(out.GetStatus()) || out.GetExitCode() != 137 {
		t.Errorf("status = %v, exit code = %d, err = %v", out.GetStatus(), out.GetExitCode(), err)
	}
}

func TestContainerReturnsBeforeALongCommandEnds(t *testing.T) {
	c, _ := newContainer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	id, err := c.Start(ctx, []string{"sleep", "30"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	out, err := c.Output(ctx, id, 0, 0, 50*time.Millisecond)

	if err != nil || status.Settled(out.GetStatus()) {
		t.Errorf("status = %v, err = %v", out.GetStatus(), err)
	}
}

func TestContainerReadsAndWritesFiles(t *testing.T) {
	c, root := newContainer(t)
	ctx := context.Background()

	if err := c.WriteFile(ctx, "repo/a dir/$(x).txt", []byte("content\n")); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadFile(ctx, "repo/a dir/$(x).txt")
	if err != nil || string(got) != "content\n" {
		t.Errorf("content = %q, err = %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "repo", "a dir", "$(x).txt")); err != nil {
		t.Error(err)
	}

	// Something the model can correct, not a failure of the workspace.
	if _, err := c.ReadFile(ctx, "none"); grpcstatus.Code(err) != codes.NotFound || !strings.Contains(err.Error(), "none") {
		t.Errorf("err = %v", err)
	}
}
