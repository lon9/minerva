package workspace_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/services/workspace"
)

const (
	testProject = "proj-1"
	testEnvID   = "env-uuid-1"
	testNS      = "env-" + testEnvID
	testImage   = "docker.io/library/debian:stable-slim"
	testHost    = "registry.example.com"
)

var testNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

type directory struct{}

func (directory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	if projectID != testProject || environmentID != testEnvID {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return envensure.Info{ID: testEnvID, ProjectID: testProject, Name: "Production"}, nil
}

// execCall is what the fake executor was asked to run.
type execCall struct {
	namespace, pod string
	argv           []string
	stdin          string
}

type fakeExecutor struct {
	calls []execCall
	run   func(c execCall, stdout, stderr io.Writer) (int, error)
}

func (f *fakeExecutor) Exec(_ context.Context, namespace, pod string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	call := execCall{namespace: namespace, pod: pod, argv: argv}
	if stdin != nil {
		b, err := io.ReadAll(stdin)
		if err != nil {
			return 0, err
		}
		call.stdin = string(b)
	}
	f.calls = append(f.calls, call)
	if f.run == nil {
		return 0, nil
	}
	return f.run(call, stdout, stderr)
}

func newScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	return scheme
}

func readyEnvironment() *paasv1beta1.Environment {
	env := &paasv1beta1.Environment{
		ObjectMeta: metav1.ObjectMeta{Name: testNS},
		Spec:       paasv1beta1.EnvironmentSpec{ProjectID: testProject, EnvironmentID: testEnvID},
	}
	apimeta.SetStatusCondition(&env.Status.Conditions, metav1.Condition{Type: paasv1beta1.ConditionNamespaceReady, Status: metav1.ConditionTrue, Reason: "Ready"})
	return env
}

func wsID(n int) string { return fmt.Sprintf("ws-%010d", n) }

type fixture struct {
	svc  *workspace.Service
	kube client.Client
	exec *fakeExecutor
}

func newFixture(t *testing.T, objs []client.Object, opts ...workspace.Option) fixture {
	t.Helper()
	kube := fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(append(objs, readyEnvironment())...).
		WithStatusSubresource(&paasv1beta1.Environment{}, &paasv1beta1.Workspace{}).Build()
	exec := &fakeExecutor{}
	var n atomic.Int64
	all := append([]workspace.Option{
		workspace.WithImages(workspace.Images{Platform: []string{testImage}, RegistryHost: testHost}),
		workspace.WithClock(func() time.Time { return testNow }),
		workspace.WithIDGenerator(func() string { return wsID(int(n.Add(1))) }),
	}, opts...)
	return fixture{svc: workspace.NewService(kube, directory{}, exec, all...), kube: kube, exec: exec}
}

func existingWorkspace(n int, phase paasv1beta1.WorkspacePhase) *paasv1beta1.Workspace {
	ws := &paasv1beta1.Workspace{
		ObjectMeta: metav1.ObjectMeta{Name: wsID(n), Namespace: testNS, Labels: map[string]string{
			paasv1beta1.LabelProjectID: testProject, paasv1beta1.LabelEnvironmentID: testEnvID,
		}},
		Spec: paasv1beta1.WorkspaceSpec{Name: fmt.Sprintf("w%d", n), Image: testImage, Plan: paasv1beta1.WorkspacePlanSmall,
			Network: paasv1beta1.WorkspaceNetworkNone, ExpireTime: metav1.NewTime(testNow.Add(time.Hour))},
		Status: paasv1beta1.WorkspaceStatus{Phase: phase},
	}
	return ws
}

func createInput() workspace.CreateInput {
	return workspace.CreateInput{ProjectID: testProject, EnvironmentID: testEnvID, Name: "try", Image: testImage}
}

func TestCreateWorkspaceTakesTheClosedDefaults(t *testing.T) {
	f := newFixture(t, nil)

	ws, err := f.svc.CreateWorkspace(context.Background(), createInput())

	require.NoError(t, err)
	assert.Equal(t, wsID(1), ws.Name)
	assert.Equal(t, testNS, ws.Namespace)
	assert.Equal(t, paasv1beta1.WorkspaceNetworkNone, ws.Spec.Network)
	assert.Equal(t, paasv1beta1.WorkspacePlanSmall, ws.Spec.Plan)
	assert.Equal(t, testNow.Add(time.Hour), ws.Spec.ExpireTime.UTC())
}

func TestCreateWorkspaceImages(t *testing.T) {
	cases := []struct {
		name, image string
		ok          bool
	}{
		{"platform image", testImage, true},
		{"own repository", testHost + "/" + testProject + "/tool:v1", true},
		{"another project's repository", testHost + "/proj-2/tool:v1", false},
		{"not on the list", "docker.io/library/alpine", false},
		{"the list is compared as written", "debian:stable-slim", false},
		{"dot segments", testHost + "/" + testProject + "/../proj-2/tool", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, nil)
			in := createInput()
			in.Image = tc.image

			_, err := f.svc.CreateWorkspace(context.Background(), in)

			if tc.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, workspace.ErrInvalidArgument)
			assert.Contains(t, err.Error(), testImage, "the refusal says what is allowed")
		})
	}
}

func TestCreateWorkspaceRefusesTTLOutOfRange(t *testing.T) {
	for _, ttl := range []time.Duration{time.Second, 25 * time.Hour, -time.Minute} {
		f := newFixture(t, nil)
		in := createInput()
		in.TTL = ttl

		_, err := f.svc.CreateWorkspace(context.Background(), in)

		assert.ErrorIs(t, err, workspace.ErrInvalidArgument, ttl.String())
	}
}

func TestCreateWorkspaceEnforcesNameAndProjectLimit(t *testing.T) {
	t.Run("duplicate name", func(t *testing.T) {
		f := newFixture(t, nil)
		_, err := f.svc.CreateWorkspace(context.Background(), createInput())
		require.NoError(t, err)

		_, err = f.svc.CreateWorkspace(context.Background(), createInput())

		assert.ErrorIs(t, err, workspace.ErrDuplicateName)
	})
	t.Run("limit counts live workspaces only", func(t *testing.T) {
		expired := existingWorkspace(91, paasv1beta1.WorkspacePhaseReady)
		expired.Spec.ExpireTime = metav1.NewTime(testNow.Add(-time.Second))
		f := newFixture(t, []client.Object{existingWorkspace(90, paasv1beta1.WorkspacePhaseFailed), expired}, workspace.WithMaxWorkspaces(2))
		_, err := f.svc.CreateWorkspace(context.Background(), createInput())
		require.NoError(t, err)

		in := createInput()
		in.Name = "second"
		_, err = f.svc.CreateWorkspace(context.Background(), in)

		require.ErrorIs(t, err, workspace.ErrLimitExceeded)
		// The refused name is free again.
		require.NoError(t, f.svc.DeleteWorkspace(context.Background(), testProject, testEnvID, wsID(1)))
		_, err = f.svc.CreateWorkspace(context.Background(), in)
		assert.NoError(t, err)
	})
}

func TestGetWorkspaceHidesOtherScopes(t *testing.T) {
	f := newFixture(t, []client.Object{existingWorkspace(1, paasv1beta1.WorkspacePhaseReady)})

	_, err := f.svc.GetWorkspace(context.Background(), "proj-2", testEnvID, wsID(1))

	assert.ErrorIs(t, err, workspace.ErrNotFound)
}

func execInput(command ...string) workspace.ExecInput {
	return workspace.ExecInput{ProjectID: testProject, EnvironmentID: testEnvID, WorkspaceID: wsID(1), Command: command}
}

func readyFixture(t *testing.T) fixture {
	return newFixture(t, []client.Object{existingWorkspace(1, paasv1beta1.WorkspacePhaseReady)})
}

func TestExecCommandRunsUnderTimeoutInTheWorkspacePod(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = func(_ execCall, stdout, stderr io.Writer) (int, error) {
		_, _ = io.WriteString(stdout, "out\xff")
		_, _ = io.WriteString(stderr, "err")
		return 3, nil
	}

	res, err := f.svc.ExecCommand(context.Background(), execInput("ls", "-l"))

	require.NoError(t, err)
	require.Len(t, f.exec.calls, 1)
	assert.Equal(t, execCall{namespace: testNS, pod: wsID(1), argv: []string{"timeout", "-s", "KILL", "30", "ls", "-l"}}, f.exec.calls[0])
	require.NotNil(t, res.ExitCode)
	assert.Equal(t, 3, *res.ExitCode)
	assert.Equal(t, "out�", res.Stdout)
	assert.Equal(t, "err", res.Stderr)
	assert.False(t, res.TimedOut)
}

func TestExecCommandCutsLongOutput(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = func(_ execCall, stdout, _ io.Writer) (int, error) {
		n, err := io.WriteString(stdout, strings.Repeat("a", workspace.MaxOutputBytes+1))
		assert.Equal(t, workspace.MaxOutputBytes+1, n, "the command must not be blocked by the cap")
		return 0, err
	}

	res, err := f.svc.ExecCommand(context.Background(), execInput("yes"))

	require.NoError(t, err)
	assert.Len(t, res.Stdout, workspace.MaxOutputBytes)
	assert.True(t, res.StdoutTruncated)
	assert.False(t, res.StderrTruncated)
}

func TestExecCommandReportsATimeoutByTheTimePassed(t *testing.T) {
	now := testNow
	f := newFixture(t, []client.Object{existingWorkspace(1, paasv1beta1.WorkspacePhaseReady)},
		workspace.WithClock(func() time.Time { return now }))
	f.exec.run = func(execCall, io.Writer, io.Writer) (int, error) {
		now = now.Add(2 * time.Second)
		return 143, nil
	}
	in := execInput("sleep", "60")
	in.Timeout = 2 * time.Second

	res, err := f.svc.ExecCommand(context.Background(), in)

	require.NoError(t, err)
	assert.True(t, res.TimedOut)
	assert.Nil(t, res.ExitCode)
}

func TestExecCommandRefusals(t *testing.T) {
	cases := map[string]struct {
		in   workspace.ExecInput
		ws   *paasv1beta1.Workspace
		want error
	}{
		"no command":       {in: execInput(), ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseReady), want: workspace.ErrInvalidArgument},
		"NUL in command":   {in: execInput("echo", "a\x00"), ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseReady), want: workspace.ErrInvalidArgument},
		"not ready":        {in: execInput("ls"), ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseProvisioning), want: workspace.ErrNotReady},
		"failed":           {in: execInput("ls"), ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseFailed), want: workspace.ErrNotReady},
		"timeout too long": {in: workspace.ExecInput{Command: []string{"ls"}, Timeout: time.Minute}, ws: existingWorkspace(1, paasv1beta1.WorkspacePhaseReady), want: workspace.ErrInvalidArgument},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, []client.Object{tc.ws})

			_, err := f.svc.ExecCommand(context.Background(), tc.in)

			require.ErrorIs(t, err, tc.want)
			assert.Empty(t, f.exec.calls)
		})
	}
}

func sum(b string) string {
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

func TestWriteFilePassesThePathAsAnArgumentAndVerifies(t *testing.T) {
	f := readyFixture(t)
	content := "hello\n"
	f.exec.run = func(c execCall, stdout, _ io.Writer) (int, error) {
		_, err := fmt.Fprintf(stdout, "%d\n%s  -\n", len(c.stdin), sum(c.stdin))
		return 0, err
	}

	file, err := f.svc.WriteFile(context.Background(), testProject, testEnvID, wsID(1), "dir/-a; rm -rf .", []byte(content))

	require.NoError(t, err)
	assert.Equal(t, "dir/-a; rm -rf .", file.Path)
	assert.Equal(t, sum(content), file.SHA256)
	argv := f.exec.calls[0].argv
	assert.Equal(t, []string{"./dir/-a; rm -rf .", strconv.Itoa(len(content))}, argv[len(argv)-2:])
	assert.NotContains(t, argv[6], "rm -rf", "the path is never part of the script")
	assert.Equal(t, content, f.exec.calls[0].stdin)
}

func TestWriteFileFailsWhenTheContentArrivedShort(t *testing.T) {
	f := readyFixture(t)
	f.exec.run = func(_ execCall, stdout, _ io.Writer) (int, error) {
		_, err := fmt.Fprintf(stdout, "3\n%s  -\n", sum("hel"))
		return 0, err
	}

	_, err := f.svc.WriteFile(context.Background(), testProject, testEnvID, wsID(1), "a", []byte("hello"))

	assert.ErrorIs(t, err, workspace.ErrTransfer)
}

func TestFilePathsStayBelowTheWorkspace(t *testing.T) {
	for _, path := range []string{"", ".", "..", "../x", "a/../../x", "/etc/passwd", "dir/", "a\x00"} {
		f := readyFixture(t)

		_, err := f.svc.WriteFile(context.Background(), testProject, testEnvID, wsID(1), path, nil)
		_, readErr := f.svc.ReadFile(context.Background(), testProject, testEnvID, wsID(1), path)

		assert.ErrorIs(t, err, workspace.ErrInvalidArgument, "write %q", path)
		assert.ErrorIs(t, readErr, workspace.ErrInvalidArgument, "read %q", path)
		assert.Empty(t, f.exec.calls)
	}
}

func TestReadFile(t *testing.T) {
	serve := func(content, hash string, code int) func(execCall, io.Writer, io.Writer) (int, error) {
		return func(_ execCall, stdout, stderr io.Writer) (int, error) {
			_, _ = fmt.Fprintf(stderr, "%s  -\n", hash)
			_, _ = io.WriteString(stdout, content)
			return code, nil
		}
	}
	big := strings.Repeat("a", workspace.MaxFileBytes+1)
	cases := map[string]struct {
		run  func(execCall, io.Writer, io.Writer) (int, error)
		want error
	}{
		"whole":         {run: serve("data", sum("data"), 0)},
		"cut short":     {run: serve("da", sum("data"), 0), want: workspace.ErrTransfer},
		"not a file":    {run: serve("", "", 66), want: workspace.ErrFileNotFound},
		"too large":     {run: serve(big, sum(big), 0), want: workspace.ErrFileTooLarge},
		"refused by os": {run: serve("", "head: permission denied", 1), want: workspace.ErrFileOperation},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := readyFixture(t)
			f.exec.run = tc.run

			file, err := f.svc.ReadFile(context.Background(), testProject, testEnvID, wsID(1), "a")

			require.ErrorIs(t, err, tc.want)
			if tc.want == nil {
				assert.Equal(t, "data", string(file.Content))
			}
		})
	}
}

func TestCleanupDeletesTheProjectsWorkspaces(t *testing.T) {
	f := newFixture(t, []client.Object{existingWorkspace(1, paasv1beta1.WorkspacePhaseReady), existingWorkspace(2, paasv1beta1.WorkspacePhaseFailed)})

	found, err := f.svc.DeleteProjectWorkspaces(context.Background(), testProject)
	require.NoError(t, err)
	assert.Equal(t, 2, found)

	found, err = f.svc.DeleteProjectWorkspaces(context.Background(), testProject)
	require.NoError(t, err)
	assert.Zero(t, found)
}
