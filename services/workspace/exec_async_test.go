package workspace_test

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/workspace"
)

const testExecID = "ex-0123456789ab"

func startInput(command ...string) workspace.StartExecInput {
	return workspace.StartExecInput{ProjectID: testProject, EnvironmentID: testEnvID, WorkspaceID: wsID(1), Command: command}
}

func getInput() workspace.GetExecInput {
	return workspace.GetExecInput{ProjectID: testProject, EnvironmentID: testEnvID, WorkspaceID: wsID(1), ExecID: testExecID}
}

// header is what the get script prints before the output: code, timed-out flag, the two sizes and
// the two lengths that follow.
func header(code string, timedOut int, outSize, errSize int, out, errOut string) string {
	return fmt.Sprintf("%s %d %d %d %d %d\n%s%s", code, timedOut, outSize, errSize, len(out), len(errOut), out, errOut)
}

func replyWith(text string) func(execCall, io.Writer, io.Writer) (int, error) {
	return func(_ execCall, stdout, _ io.Writer) (int, error) {
		_, err := io.WriteString(stdout, text)
		return 0, err
	}
}

func TestStartExecRunsTheCommandDetachedAndReturnsItsID(t *testing.T) {
	f := readyFixture(t)

	id, err := f.svc.StartExec(context.Background(), startInput("make", "test"))

	require.NoError(t, err)
	assert.Regexp(t, regexp.MustCompile(`^ex-[0-9a-f]{12}$`), id)
	require.Len(t, f.exec.calls, 1)
	argv := f.exec.calls[0].argv
	assert.Equal(t, []string{"timeout", "-s", "KILL"}, argv[:3])
	assert.Equal(t, []string{"sh", "-c"}, argv[4:6])
	// The directory, the limit and the command are positional parameters, never script text.
	assert.Equal(t, []string{"sh", "/tmp/.minerva/exec/" + id, "600", "make", "test"}, argv[7:])
}

func TestStartExecRefusals(t *testing.T) {
	long := startInput("ls")
	long.Timeout = 3 * time.Hour
	cases := map[string]struct {
		in   workspace.StartExecInput
		ws   *paasv1beta1.Workspace
		want error
	}{
		"no command":       {in: startInput(), ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseReady), want: workspace.ErrInvalidArgument},
		"timeout too long": {in: long, ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseReady), want: workspace.ErrInvalidArgument},
		"not ready":        {in: startInput("ls"), ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseProvisioning), want: workspace.ErrNotReady},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, []client.Object{tc.ws})

			_, err := f.svc.StartExec(context.Background(), tc.in)

			require.ErrorIs(t, err, tc.want)
			assert.Empty(t, f.exec.calls)
		})
	}
}

func TestStartExecFailsWhenTheScriptCouldNotSetUp(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = func(execCall, io.Writer, io.Writer) (int, error) { return 1, nil }

	_, err := f.svc.StartExec(context.Background(), startInput("ls"))

	require.Error(t, err)
}

func TestGetExecReportsARunningCommandAndItsOutputSoFar(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = replyWith(header("-", 0, 5, 0, "hello", ""))

	got, err := f.svc.GetExec(context.Background(), getInput())

	require.NoError(t, err)
	assert.Equal(t, workspace.ExecRunning, got.State)
	assert.Nil(t, got.ExitCode)
	assert.Equal(t, "hello", got.Stdout)
	assert.EqualValues(t, 5, got.StdoutNext)
	assert.False(t, got.MoreOutput)
}

func TestGetExecPassesTheIDOffsetsAndWaitAsArguments(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = replyWith(header("0", 0, 0, 0, "", ""))
	in := getInput()
	in.StdoutOffset, in.StderrOffset, in.Wait = 7, 9, 20*time.Second

	_, err := f.svc.GetExec(context.Background(), in)

	require.NoError(t, err)
	argv := f.exec.calls[0].argv
	assert.Equal(t, []string{"sh", "/tmp/.minerva/exec/" + testExecID, "7", "9", fmt.Sprint(workspace.MaxOutputBytes), "20"}, argv[7:])
	assert.Equal(t, "30", argv[3], "the exec limit must outlast the wait")
}

func TestGetExecReportsExitAndTimeout(t *testing.T) {
	cases := map[string]struct {
		reply    string
		state    workspace.ExecState
		exitCode *int
	}{
		"exited":    {reply: header("3", 0, 0, 3, "", "bad"), state: workspace.ExecExited, exitCode: ptr(3)},
		"timed out": {reply: header("137", 1, 0, 0, "", ""), state: workspace.ExecTimedOut},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := readyFixture(t)
			f.exec.run = replyWith(tc.reply)

			got, err := f.svc.GetExec(context.Background(), getInput())

			require.NoError(t, err)
			assert.Equal(t, tc.state, got.State)
			assert.Equal(t, tc.exitCode, got.ExitCode)
		})
	}
}

func TestGetExecSaysWhenMoreOutputRemainsAndKeepsRunesWhole(t *testing.T) {
	f := readyFixture(t)
	// "あ" is 3 bytes; the chunk ends after 2 of them, with more in the file.
	chunk := "ab" + "あ"[:2]
	f.exec.run = replyWith(header("0", 0, 7, 0, chunk, ""))

	got, err := f.svc.GetExec(context.Background(), getInput())

	require.NoError(t, err)
	assert.Equal(t, "ab", got.Stdout)
	assert.EqualValues(t, 2, got.StdoutNext, "the incomplete rune is read again next time")
	assert.True(t, got.MoreOutput)
}

func TestGetExecUnknownIDIsNotFound(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = func(execCall, io.Writer, io.Writer) (int, error) { return 66, nil }

	_, err := f.svc.GetExec(context.Background(), getInput())

	require.ErrorIs(t, err, workspace.ErrExecNotFound)
}

func TestGetExecRefusals(t *testing.T) {
	bad := map[string]func(*workspace.GetExecInput){
		"id with a path":  func(in *workspace.GetExecInput) { in.ExecID = "../etc" },
		"empty id":        func(in *workspace.GetExecInput) { in.ExecID = "" },
		"negative offset": func(in *workspace.GetExecInput) { in.StdoutOffset = -1 },
		"wait too long":   func(in *workspace.GetExecInput) { in.Wait = 31 * time.Second },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			f := readyFixture(t)
			in := getInput()
			mutate(&in)

			_, err := f.svc.GetExec(context.Background(), in)

			require.ErrorIs(t, err, workspace.ErrInvalidArgument)
			assert.Empty(t, f.exec.calls)
		})
	}
}

func TestGetExecRejectsAStreamShorterThanItsHeader(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = replyWith("0 0 5 0 5 0\nhe")

	_, err := f.svc.GetExec(context.Background(), getInput())

	require.ErrorIs(t, err, workspace.ErrTransfer)
}

func ptr[T any](v T) *T { return &v }
