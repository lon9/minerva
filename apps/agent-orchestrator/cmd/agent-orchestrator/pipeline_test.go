package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/apps/agent-orchestrator/internal/agent"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/codehost"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/config"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/gitrepo"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/llm"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/repoconfig"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/work"
	"github.com/lon9/minerva/apps/agent-orchestrator/internal/workplace"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

const (
	sentinelIssue   = "sentinel-issue-text"
	sentinelCommand = "echo sentinel-model-command"
)

func shell(t *testing.T, dir string, argv ...string) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
}

// fakePlatform plays the minerva API. The commands really run, with directories in the place of a
// workspace's mounts, and change has its way with the agent's clone before it is published.
type fakePlatform struct {
	t         *testing.T
	volumeDir string
	change    func(dir string)
	// helperDelay is how long a workspace other than an agent's takes to start.
	helperDelay time.Duration
	// deleteErr makes removing a workspace fail.
	deleteErr error
	// fail makes the command that starts with failOn fail.
	failOn string
	fail   error
	// openErr makes creating any workspace but the agent's fail.
	openErr error

	mu       sync.Mutex
	tasks    int
	disks    []string
	calls    []string
	commands []string
	// taskOf and agents tell of each workspace which Task it is of, and whether an agent works in it.
	taskOf map[string]string
	agents map[string]bool
	// open counts the workspaces there are, and peak the most there were.
	open, peak int
}

func (f *fakePlatform) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakePlatform) VolumeID(context.Context, string) (string, error) { return "v1", nil }

func (f *fakePlatform) CreateTask(context.Context, *projectv1.CreateTaskRequest) (*projectv1.Task, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks++
	return &projectv1.Task{TaskId: fmt.Sprintf("t%d", f.tasks)}, nil
}

func (f *fakePlatform) CloseTask(_ context.Context, id string) (*projectv1.Task, error) {
	f.record("CloseTask " + id)
	return nil, nil
}

func (f *fakePlatform) CreateWorkspace(_ context.Context, request *workspacev1.CreateWorkspaceRequest) (*workspacev1.Workspace, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.openErr != nil && len(f.disks) > 0 {
		return nil, f.openErr
	}
	if request.GetPlan() != workspacev1.WorkspacePlan_WORKSPACE_PLAN_MEDIUM {
		f.t.Errorf("plan = %v", request.GetPlan())
	}
	// Each has the directory of its own Task: no two may share one.
	if err := os.MkdirAll(filepath.Join(f.volumeDir, "tasks"), 0o755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Join(f.volumeDir, "tasks", request.GetTaskId()), 0o755); err != nil {
		return nil, err
	}
	f.disks = append(f.disks, f.t.TempDir())
	id := fmt.Sprintf("w%d", len(f.disks))
	if f.taskOf == nil {
		f.taskOf, f.agents = map[string]string{}, map[string]bool{}
	}
	f.taskOf[id], f.agents[id] = request.GetTaskId(), !helperName.MatchString(request.GetName())
	f.open++
	f.peak = max(f.peak, f.open)
	return &workspacev1.Workspace{WorkspaceId: id}, nil
}

// helperName is that of a workspace for checks or for generated files.
var helperName = regexp.MustCompile(`-[cg]\d+$`)

func (f *fakePlatform) WaitWorkspace(_ context.Context, id string) error {
	if !f.isAgent(id) {
		time.Sleep(f.helperDelay)
	}
	return nil
}

func (f *fakePlatform) DeleteWorkspace(_ context.Context, id string) error {
	f.record("DeleteWorkspace " + id)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.open--
	return f.deleteErr
}

func (f *fakePlatform) isAgent(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.agents[id]
}

func (f *fakePlatform) task(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.taskOf[id]
}

// disk is the workspace's own directory. The nth workspace belongs to the nth Task.
func (f *fakePlatform) disk(id string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := strconv.Atoi(id[1:])
	if err != nil {
		f.t.Fatal(err)
	}
	return f.disks[n-1]
}

func (f *fakePlatform) Exec(_ context.Context, id string, command ...string) error {
	line := strings.Join(command, " ")
	f.mu.Lock()
	f.commands = append(f.commands, line)
	f.mu.Unlock()
	if f.fail != nil && strings.HasPrefix(line, f.failOn) {
		return f.fail
	}
	disk := f.disk(id)
	if f.isAgent(id) && command[0] == "sh" && strings.Contains(line, gitrepo.BundleName) {
		f.change(filepath.Join(disk, "repo"))
	}
	argv := slices.Clone(command)
	for i, arg := range argv {
		for mount, dir := range map[string]string{
			"/workspace/": disk, "/work/": filepath.Join(f.volumeDir, "tasks", f.task(id)), "/shared/": filepath.Join(f.volumeDir, "shared"),
		} {
			if rest, ok := strings.CutPrefix(arg, mount); ok {
				argv[i] = filepath.Join(dir, rest)
			}
		}
	}
	shell(f.t, disk, argv...)
	return nil
}

// shellWorkspace runs what is started in it, one command at a time.
type shellWorkspace struct {
	toolRecorder
	disk   string
	result *workspacev1.GetExecResponse
}

func (w *shellWorkspace) Start(ctx context.Context, argv []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.WaitDelay = w.disk, time.Second
	out, _ := cmd.CombinedOutput()
	code := int32(cmd.ProcessState.ExitCode())
	w.result = &workspacev1.GetExecResponse{
		Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}, ExitCode: &code, Stdout: string(out),
	}
	if ctx.Err() != nil {
		w.result.Status.Phase, w.result.ExitCode = commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, nil
	}
	return "ex", nil
}

func (w *shellWorkspace) ReadFile(_ context.Context, name string) ([]byte, error) {
	content, err := os.ReadFile(filepath.Join(w.disk, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, status.Error(codes.NotFound, "no such file")
	}
	return content, err
}

func (w *shellWorkspace) Output(context.Context, string, int64, int64, time.Duration) (*workspacev1.GetExecResponse, error) {
	return w.result, nil
}

type toolRecorder struct{ commands [][]string }

func (r *toolRecorder) Start(_ context.Context, argv []string, _ time.Duration) (string, error) {
	r.commands = append(r.commands, argv)
	return "ex-1", nil
}

func (r *toolRecorder) Output(context.Context, string, int64, int64, time.Duration) (*workspacev1.GetExecResponse, error) {
	code := int32(0)
	return &workspacev1.GetExecResponse{Status: &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, Reason: "Exited"}, ExitCode: &code}, nil
}

func (r *toolRecorder) ReadFile(context.Context, string) ([]byte, error) { return nil, nil }

func (r *toolRecorder) WriteFile(context.Context, string, []byte) error { return nil }

// approves is a reviewer that finds nothing.
type approves struct{}

func (approves) Run(context.Context, string) (agent.Outcome, error) {
	return agent.Outcome{Review: &agent.Report{}}, nil
}

type scripted struct {
	replies []llm.Response
	asked   int
	// messages are those of the last request.
	messages []llm.Message
}

func (s *scripted) Complete(_ context.Context, messages []llm.Message, _ []llm.Tool) (llm.Response, error) {
	s.asked++
	s.messages = messages
	return s.replies[min(s.asked, len(s.replies))-1], nil
}

func reply(name, arguments string) llm.Response {
	return llm.Response{TotalTokens: 1, Message: llm.Message{Role: llm.RoleAssistant, ToolCalls: []llm.ToolCall{
		{ID: "1", Type: "function", Function: llm.FunctionCall{Name: name, Arguments: arguments}},
	}}}
}

var (
	runsACommand = reply("run_command", `{"command":"`+sentinelCommand+`"}`)
	finishes     = reply("finish", `{"title":"Fix","summary":"Done"}`)
)

// fakeHost plays GitHub: the repository is a local one, and pull requests are only recorded.
type fakeHost struct {
	// mu guards what runs at once write.
	mu     sync.Mutex
	remote codehost.Remote
	// remoteAsked counts how often the credentials were asked for.
	remoteAsked int
	opened      []codehost.PullRequest
	err         error
	// existing is what FindPullRequest finds.
	existing *codehost.Existing
	// answerLost has a pull request be opened although an error is returned.
	answerLost bool
	// report is what CI says, asked how often and about what, and updated what the pull request was
	// made to tell.
	report    codehost.CIReport
	reportErr error
	asked     []string
	updated   []codehost.PullRequest
	updateErr error
	// marked is what MarkedIssue returns the error of, and looked the numbers it was asked for.
	marked error
	looked []int
	// overlaps is what Overlaps returns, and compared the paths it was asked about.
	overlaps    codehost.Overlaps
	overlapsErr error
	compared    []string
	// file is what File returns, nil if there is none.
	file []byte
	// reviewed are the branches whose reviews were asked for.
	reviewed []string
	// requests are those that stand on the pull request.
	requests []codehost.ChangeRequest
	// pull, rules and commits are what is told about merging, ciOf what CI says about single commits,
	// and merged and drafts what was done.
	pull     codehost.PullState
	rules    codehost.MergeRules
	rulesErr error
	commits  map[string]codehost.CommitState
	ciOf     map[string]codehost.CIReport
	mergeErr error
	merged   []string
	drafts   []bool
}

func (h *fakeHost) PullState(context.Context, int) (codehost.PullState, error) { return h.pull, nil }

func (h *fakeHost) BranchCI(ctx context.Context, commit, _ string) (codehost.CIReport, error) {
	return h.CI(ctx, commit)
}

func (h *fakeHost) SetDraft(_ context.Context, _ string, draft bool) error {
	h.drafts = append(h.drafts, draft)
	return nil
}

func (h *fakeHost) Merge(_ context.Context, _ int, commit, title, _ string) (string, error) {
	if h.mergeErr != nil {
		return "", h.mergeErr
	}
	h.merged = append(h.merged, commit+" "+title)
	return mergeCommit, nil
}

func (h *fakeHost) MergeRules(context.Context, string) (codehost.MergeRules, error) {
	return h.rules, h.rulesErr
}

func (h *fakeHost) Commit(_ context.Context, ref string) (codehost.CommitState, error) {
	commit, ok := h.commits[ref]
	if !ok {
		return codehost.CommitState{}, fmt.Errorf("no commit %s", ref)
	}
	return commit, nil
}

func (h *fakeHost) Reviews(_ context.Context, branch string, seen []int64) (codehost.Reviews, error) {
	h.reviewed = append(h.reviewed, fmt.Sprintf("%s without %d", branch, seen))
	return codehost.Reviews{PullRequest: 1, Open: true, Requests: h.requests}, nil
}

func (h *fakeHost) File(context.Context, string, int) ([]byte, error) {
	if h.file == nil {
		return nil, fs.ErrNotExist
	}
	return h.file, nil
}

func (h *fakeHost) MarkedIssues(_ context.Context, label string) ([]codehost.Issue, error) {
	return []codehost.Issue{{Number: 5, Mark: label}}, nil
}

func (h *fakeHost) MarkedIssue(_ context.Context, _ string, number int) (codehost.Issue, error) {
	h.looked = append(h.looked, number)
	return codehost.Issue{Number: number, Mark: "m1"}, h.marked
}

func (h *fakeHost) Overlaps(_ context.Context, _ string, paths []string) (codehost.Overlaps, error) {
	h.compared = paths
	return h.overlaps, h.overlapsErr
}

func (h *fakeHost) CI(_ context.Context, commit string) (codehost.CIReport, error) {
	h.asked = append(h.asked, commit)
	if report, ok := h.ciOf[commit]; ok {
		return report, h.reportErr
	}
	return h.report, h.reportErr
}

func (h *fakeHost) UpdatePullRequest(_ context.Context, number int, request codehost.PullRequest) error {
	if h.updateErr != nil {
		return h.updateErr
	}
	if number != 1 {
		return fmt.Errorf("no pull request %d", number)
	}
	h.updated = append(h.updated, request)
	return nil
}

func (h *fakeHost) FindPullRequest(context.Context, string) (codehost.Existing, bool, error) {
	if h.existing == nil {
		return codehost.Existing{}, false, nil
	}
	return *h.existing, true, nil
}

func (h *fakeHost) Comment(context.Context, codehost.Comment) (int64, error) { return 1, nil }

func (h *fakeHost) Replies(context.Context, int, int64) ([]codehost.Reply, error) { return nil, nil }

func (h *fakeHost) Notify(context.Context, codehost.Notice) (int, error) { return 1, nil }

func (h *fakeHost) Remote(context.Context) (codehost.Remote, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remoteAsked++
	return h.remote, nil
}

func (h *fakeHost) OpenPullRequest(_ context.Context, request codehost.PullRequest) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.err; err != nil {
		if h.answerLost {
			h.existing = &codehost.Existing{URL: "https://example.invalid/pull/1", Number: 1}
		}
		return "", err
	}
	h.opened = append(h.opened, request)
	h.existing = &codehost.Existing{URL: "https://example.invalid/pull/1", Number: 1}
	return h.existing.URL, nil
}

// fakeJournal remembers what a run stores. confirm is asked before each publishing step.
type fakeJournal struct {
	base          gitrepo.Base
	publication   *work.Publication
	confirm       func(step int) error
	confirmed     int
	steps, tokens int
	stopped       bool
	mu            sync.Mutex
	places        map[string]string
	// slots bounds the workspaces of the runs that share it, and nil bounds nothing. merging is the lock of
	// the runs that share it.
	slots   chan struct{}
	merging *sync.Mutex
}

func (j *fakeJournal) TakeSlot(ctx context.Context) (func(), error) {
	if j.slots == nil {
		return func() {}, nil
	}
	select {
	case j.slots <- struct{}{}:
		return sync.OnceFunc(func() { <-j.slots }), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (j *fakeJournal) LockMerging(context.Context) (work.Lock, error) {
	if j.merging == nil {
		return &fakeLock{release: func() {}}, nil
	}
	j.merging.Lock()
	return &fakeLock{release: j.merging.Unlock}, nil
}

type fakeLock struct {
	gone    error
	release func()
}

func (l *fakeLock) Check(context.Context) error { return l.gone }
func (l *fakeLock) Release()                    { l.release() }

func (j *fakeJournal) SaveBase(_ context.Context, base gitrepo.Base) error { j.base = base; return nil }
func (j *fakeJournal) SavePublication(_ context.Context, p work.Publication) error {
	j.publication = &p
	return nil
}
func (j *fakeJournal) Confirm(context.Context) error {
	j.confirmed++
	if j.confirm == nil {
		return nil
	}
	return j.confirm(j.confirmed)
}
func (j *fakeJournal) MergingStopped(context.Context) (bool, error) { return j.stopped, nil }
func (j *fakeJournal) Used(steps, tokens int)                       { j.steps, j.tokens = j.steps+steps, j.tokens+tokens }
func (j *fakeJournal) PlaceOpened(_ context.Context, place workplace.Workplace) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.places == nil {
		j.places = map[string]string{}
	}
	j.places[place.TaskID] = place.WorkspaceID
}
func (j *fakeJournal) PlaceClosed(_ context.Context, place workplace.Workplace) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.places, place.TaskID)
}

// claimed is the first run of the work "run1", as later runs of it are made from.
func claimed() work.Claim {
	return work.Claim{RunID: "r1", TokensLeftToday: 1_000_000, Work: work.Work{ID: "run1", Issue: sentinelIssue, Attempts: 1}}
}

func runOnce(p *pipeline) (string, error) {
	result, err := p.Run(context.Background(), claimed(), &fakeJournal{})
	return result.PullRequestURL, err
}

func hostOf(p *pipeline) *fakeHost { return p.host.(*fakeHost) }

// branches lists the branches of the repository the pipeline works on.
func branches(t *testing.T, p *pipeline) string {
	t.Helper()
	out, err := exec.Command("git", "-C", hostOf(p).remote.URL, "for-each-ref", "--format=%(refname:short)", "refs/heads/").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(out)), " ")
}

func newPipeline(t *testing.T, model agent.Model) (*pipeline, *fakePlatform, *toolRecorder) {
	t.Helper()
	origin, volume := t.TempDir(), t.TempDir()
	shell(t, origin, "git", "init", "--quiet", "--initial-branch=main")
	shell(t, origin, "git", "commit", "--quiet", "--allow-empty", "-m", "first")
	store, err := gitrepo.New(volume, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	platform := &fakePlatform{t: t, volumeDir: volume, change: func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, "fixed.txt"), []byte("fixed"), 0o644); err != nil {
			t.Fatal(err)
		}
	}}
	tools := &toolRecorder{}
	return &pipeline{
		cfg: config.Config{MaxSteps: 3, MaxTokens: 100, MaxDuration: time.Minute, WorkspaceImage: "img", WorkspacePlan: "medium"},
		api: platform,
		workspaces: func(id string) agent.Workspace {
			if platform.isAgent(id) {
				return tools
			}
			return &shellWorkspace{disk: platform.disk(id)}
		},
		store:      store,
		host:       &fakeHost{remote: codehost.Remote{URL: origin}},
		newEngine:  testEngine(model),
		newPlanner: testEngine(model),
		// It finds nothing and uses nothing: what a review does is tested in review_test.go.
		newReviewer: func(agent.Job) agent.Engine { return approves{} },
	}, platform, tools
}

func TestPipelineOpensAPullRequestForTheAgentsWork(t *testing.T) {
	p, platform, tools := newPipeline(t, &scripted{replies: []llm.Response{runsACommand, finishes}})

	url, err := runOnce(p)

	if err != nil || url != "https://example.invalid/pull/1" {
		t.Fatalf("url = %q, err = %v", url, err)
	}
	want := codehost.PullRequest{Branch: "agent/run1", Base: "main", Title: "Fix", Summary: "Done"}
	got := hostOf(p).opened
	if len(got) != 1 || got[0].Review == nil || got[0].Review.Failure != "" {
		t.Fatalf("pull requests = %+v", got)
	}
	// What the review says is tested in review_test.go.
	want.Review = got[0].Review
	if !reflect.DeepEqual(got[0], want) {
		t.Errorf("pull requests = %+v", got)
	}
	if got := branches(t, p); got != "agent/run1 main" {
		t.Errorf("branches = %q", got)
	}
	if len(platform.commands) != 5 || !strings.HasPrefix(platform.commands[0], "git clone") ||
		!strings.Contains(platform.commands[1], "checkout") ||
		!strings.Contains(platform.commands[2], "user.name") || !strings.Contains(platform.commands[3], "user.email") {
		t.Errorf("commands = %q", platform.commands)
	}
	if len(tools.commands) != 1 || !slices.Contains(tools.commands[0], "./repo") {
		t.Errorf("agent commands = %q", tools.commands)
	}
	// Command lines are recorded in the audit log.
	for _, command := range platform.commands {
		if strings.Contains(command, sentinelIssue) {
			t.Errorf("the issue is on a command line: %q", command)
		}
	}
	if !slices.Equal(platform.calls, []string{"DeleteWorkspace w1", "CloseTask t1"}) {
		t.Errorf("cleanup = %v", platform.calls)
	}
}

func TestPipelinePublishesNothingWhenTheAgentStops(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{runsACommand}})

	_, err := runOnce(p)

	if !errors.Is(err, agent.ErrStepLimit) {
		t.Fatalf("err = %v", err)
	}
	if slices.ContainsFunc(platform.commands, func(c string) bool { return strings.HasPrefix(c, "sh ") }) {
		t.Errorf("published: %q", platform.commands)
	}
	if !slices.Equal(platform.calls, []string{"DeleteWorkspace w1", "CloseTask t1"}) {
		t.Errorf("cleanup = %v", platform.calls)
	}
}

func TestPipelineReportsThatNothingChanged(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	platform.change = func(string) {}

	if _, err := runOnce(p); !errors.Is(err, gitrepo.ErrNoChanges) {
		t.Errorf("err = %v", err)
	}
}

func TestPipelinePushesNothingThatIsRefused(t *testing.T) {
	p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	platform.change = func(dir string) {
		if err := os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".github", "workflows", "x.yml"), []byte("on: push"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	_, err := runOnce(p)

	if !errors.Is(err, gitrepo.ErrRefused) {
		t.Fatalf("err = %v", err)
	}
	if got := branches(t, p); got != "main" || len(hostOf(p).opened) != 0 {
		t.Errorf("branches = %q, pull requests = %d", got, len(hostOf(p).opened))
	}
}

// A command that fails in the workspace ends the run, which still cleans up.
func TestPipelineCleansUpWhenAWorkspaceCommandFails(t *testing.T) {
	for name, failOn := range map[string]string{"clone": "git clone", "publish": "sh "} {
		t.Run(name, func(t *testing.T) {
			p, platform, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
			platform.failOn, platform.fail = failOn, errors.New("boom")

			_, err := runOnce(p)

			if !errors.Is(err, platform.fail) {
				t.Fatalf("err = %v", err)
			}
			if got := branches(t, p); got != "main" || len(hostOf(p).opened) != 0 {
				t.Errorf("branches = %q, pull requests = %d", got, len(hostOf(p).opened))
			}
			if !slices.Equal(platform.calls, []string{"DeleteWorkspace w1", "CloseTask t1"}) {
				t.Errorf("cleanup = %v", platform.calls)
			}
		})
	}
}

// The branch stays, so that the work is not lost, and the error says where it is.
func TestPipelineNamesTheBranchWhenThePullRequestFails(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	hostOf(p).err = errors.New("refused")

	_, err := runOnce(p)

	if err == nil || !strings.Contains(err.Error(), "agent/run1") {
		t.Fatalf("err = %v", err)
	}
	if got := branches(t, p); got != "agent/run1 main" {
		t.Errorf("branches = %q", got)
	}
}

// The model does not know the credentials, but what it writes is published.
func TestPipelinePublishesNoCredential(t *testing.T) {
	p, _, _ := newPipeline(t, &scripted{replies: []llm.Response{
		// A character that is removed before publishing must not hide the key from redaction.
		reply("finish", `{"title":"t sk-\u200bsentinel","summary":"s sk-\u200bsentinel"}`),
	}})
	p.cfg.LLMAPIKey = "sk-sentinel"

	if _, err := runOnce(p); err != nil {
		t.Fatal(err)
	}

	got := hostOf(p).opened[0]
	if published := strings.ReplaceAll(got.Title+got.Summary, "\u200b", ""); strings.Contains(published, "sk-sentinel") {
		t.Errorf("published %+v", got)
	}
}

// oneWork is a Store with one piece of work.
type oneWork struct {
	work.Store
	claim   work.Claim
	claimed bool
	ended   chan work.Ending
}

func (s *oneWork) TakeSlot(context.Context, string, string) (bool, error)     { return true, nil }
func (s *oneWork) FreeSlot(context.Context, string) error                     { return nil }
func (s *oneWork) Lead(context.Context) (bool, error)                         { return true, nil }
func (s *oneWork) Migrate(context.Context) error                              { return nil }
func (s *oneWork) Unmerged(context.Context) ([]work.Work, error)              { return nil, nil }
func (s *oneWork) Fire(context.Context) error                                 { return nil }
func (s *oneWork) Watched(context.Context) ([]work.Watched, error)            { return nil, nil }
func (s *oneWork) DueNotices(context.Context) ([]work.Notice, error)          { return nil, nil }
func (s *oneWork) OpenQuestions(context.Context) ([]work.OpenQuestion, error) { return nil, nil }
func (s *oneWork) DueSchedules(context.Context, []repoconfig.Schedule) ([]work.Due, error) {
	return nil, nil
}
func (s *oneWork) Reviewed(context.Context) ([]work.Reviewed, error) { return nil, nil }
func (s *oneWork) SetTriage(context.Context, bool) error             { return nil }
func (s *oneWork) NextDelivery(context.Context) (work.Delivery, bool, error) {
	return work.Delivery{}, false, nil
}
func (s *oneWork) Unended(context.Context) ([]string, error)          { return nil, nil }
func (s *oneWork) Prune(context.Context, time.Duration) error         { return nil }
func (s *oneWork) Expire(context.Context) (bool, error)               { return false, nil }
func (s *oneWork) Leftovers(context.Context) ([]work.Leftover, error) { return nil, nil }
func (s *oneWork) Claim(context.Context, string, time.Duration) (work.Claim, bool, error) {
	first := !s.claimed
	s.claimed = true
	return s.claim, first, nil
}
func (s *oneWork) Renew(context.Context, string, time.Duration) error              { return nil }
func (s *oneWork) SaveBase(context.Context, string, gitrepo.Base) error            { return nil }
func (s *oneWork) SavePublication(context.Context, string, work.Publication) error { return nil }
func (s *oneWork) AddUsage(context.Context, string, int, int) error                { return nil }
func (s *oneWork) AddPlace(context.Context, string, workplace.Workplace) error     { return nil }
func (s *oneWork) RemovePlace(context.Context, string, workplace.Workplace) error  { return nil }
func (s *oneWork) Finish(_ context.Context, _ string, ending work.Ending) error {
	s.ended <- ending
	return nil
}

// Neither a failing run nor a working one may show a credential, the issue or what the model
// wrote.
func TestRunsLogNoCredentialAndNoContent(t *testing.T) {
	const llmKey, githubToken = "sk-sentinel-llm-key", "github_pat_sentinel"
	cfg := config.Config{LLMAPIKey: llmKey, GitHubToken: githubToken}

	echo := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "you sent "+r.Header.Get("Authorization"))
	}))
	defer echo.Close()

	// Plain HTTP, so that git gets as far as sending the token.
	var tokenSent atomic.Bool
	forge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenSent.Store(tokenSent.Load() || r.Header.Get("Authorization") != "")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "you sent "+r.Header.Get("Authorization"))
	}))
	defer forge.Close()

	rejectedByTheLLM, _, _ := newPipeline(t, llm.New(echo.URL, "m", llmKey, echo.Client().Transport))
	rejectedByGitHub, _, _ := newPipeline(t, &scripted{replies: []llm.Response{finishes}})
	rejectedByGitHub.host = &fakeHost{remote: codehost.Remote{URL: forge.URL + "/owner/repo.git", Token: githubToken}}
	working, _, _ := newPipeline(t, &scripted{replies: []llm.Response{runsACommand, finishes}})
	hostOf(working).err = errors.New("GitHub answered with " + githubToken)

	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)

	var shown strings.Builder
	for _, p := range []*pipeline{rejectedByTheLLM, rejectedByGitHub, working} {
		store := &oneWork{claim: claimed(), ended: make(chan work.Ending, 1)}
		manager := work.NewManager(store, p, work.Options{Redact: cfg.Redact, FailureCode: failureCode})
		ending := <-store.ended
		manager.Shutdown()
		if ending.State != work.StateFailed {
			t.Fatalf("ending = %+v", ending)
		}
		shown.WriteString(ending.Error + "\n")
	}

	if !strings.Contains(logs.String(), "agent step") || !strings.Contains(shown.String(), "401") {
		t.Fatalf("the runs did not get where they should: %s", shown.String())
	}
	if !tokenSent.Load() {
		t.Error("the token was never sent, so its leak was not tried")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + githubToken))
	for _, secret := range []string{llmKey, githubToken, encoded, sentinelIssue, "sentinel-model-command"} {
		if strings.Contains(logs.String(), secret) || strings.Contains(shown.String(), secret) {
			t.Errorf("%q is in the log or the run's state", secret)
		}
	}
}

func TestEngineForFollowsTheConfiguration(t *testing.T) {
	if _, ok := engineFor(config.Config{Engine: config.EngineOpenAI}, "m")(agent.Job{}).(*agent.Agent); !ok {
		t.Error("openai is not the Application's own loop")
	}
	if _, ok := engineFor(config.Config{Engine: config.EngineClaude}, "m")(agent.Job{}).(*agent.Claude); !ok {
		t.Error("claude does not run the program")
	}
}
