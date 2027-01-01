package ai

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/caller"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/services/ai/agent"
)

// An analysis or a design takes minutes, longer than MCP clients and proxies
// hold a request, so it is started, runs in this process and is read with
// GetAiRun (ADR-0159). ai_runs keeps the run; only the result is kept in the
// ResultStore, for ResultTTL.
const (
	// ResultTTL is how long a finished run's result can be read.
	ResultTTL = time.Hour
	// interruptedAfter is when a run still "running" must have been lost with
	// the process that ran it: every run is cut off before.
	interruptedAfter = designTimeout + time.Minute

	maxRunsPerPrincipal = 3
	maxRunsPerProcess   = 32

	storeTimeout = 5 * time.Second

	reasonRunning       = "Running"
	reasonInterrupted   = "Interrupted"
	reasonResultExpired = "ResultExpired"
)

// ResultStore keeps run results for a limited time.
type ResultStore interface {
	Put(ctx context.Context, runID string, value []byte, ttl time.Duration) error
	// Get reports false when nothing is kept for runID.
	Get(ctx context.Context, runID string) ([]byte, bool, error)
}

// aiJob is one prepared run: everything that can fail before it starts has
// been checked. exec returns the result in the AiRun's oneof.
type aiJob struct {
	info    RunInfo
	timeout time.Duration
	what    string
	apiKey  string
	exec    func(ctx context.Context) (*aiv1.AiRun, *agent.Result, error)
}

// runGroup limits and tracks the runs this process is executing.
type runGroup struct {
	mu      sync.Mutex
	running map[string]int
	total   int
	wg      sync.WaitGroup
	ctx     context.Context
	cancel  context.CancelFunc
}

func newRunGroup() *runGroup {
	ctx, cancel := context.WithCancel(context.Background())
	return &runGroup{running: map[string]int{}, ctx: ctx, cancel: cancel}
}

func (g *runGroup) reserve(principalID string) (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.running[principalID] >= maxRunsPerPrincipal || g.total >= maxRunsPerProcess {
		return nil, connect.NewError(connect.CodeResourceExhausted, "ai: too many runs in progress; wait for one to finish")
	}
	g.running[principalID]++
	g.total++
	g.wg.Add(1)
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.running[principalID]--; g.running[principalID] == 0 {
			delete(g.running, principalID)
		}
		g.total--
		g.wg.Done()
	}, nil
}

// Wait returns once no run is executing.
func (s *ConnectServer) Wait() { s.runs.wg.Wait() }

// Shutdown waits for the runs in progress and cancels those still going when
// ctx ends; a cancelled run is recorded as failed.
func (s *ConnectServer) Shutdown(ctx context.Context) {
	done := make(chan struct{})
	go func() { defer close(done); s.runs.wg.Wait() }()
	select {
	case <-done:
	case <-ctx.Done():
		s.runs.cancel()
		<-done
	}
}

// startRun records the run, executes job in the background and returns the
// run at once.
func (s *ConnectServer) startRun(ctx context.Context, recorder *RunRecorder, job aiJob) (*aiv1.AiRun, error) {
	if s.results == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ai: runs are not configured")
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	release, err := s.runs.reserve(c.Principal.ID)
	if err != nil {
		return nil, err
	}
	active, err := recorder.Begin(ctx, job.info)
	if err != nil {
		release()
		return nil, err
	}
	// The run outlives the request but keeps its values (trace).
	runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), job.timeout)
	stop := context.AfterFunc(s.runs.ctx, cancel)
	go func() {
		defer release()
		defer cancel()
		defer stop()
		s.execute(runCtx, active, job)
	}()
	return &aiv1.AiRun{
		AiRunId: active.ID, ProjectId: job.info.ProjectID, Feature: job.info.Feature,
		Status: runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, reasonRunning, ""),
	}, nil
}

// execute runs job, keeps its result, then finishes the run: a run recorded as
// succeeded always had its result stored first.
func (s *ConnectServer) execute(ctx context.Context, active *ActiveRun, job aiJob) {
	var (
		out *aiv1.AiRun
		res *agent.Result
		err = errRunPanicked
	)
	defer func() {
		if p := recover(); p != nil {
			s.logger.ErrorContext(ctx, "ai: run panicked", "run_id", active.ID, "feature", job.info.Feature)
			err = errRunPanicked
		}
		if keepErr := s.keep(ctx, active.ID, job, out, err); keepErr != nil && err == nil {
			s.logger.ErrorContext(ctx, "ai: keep result failed", "run_id", active.ID, "error", keepErr)
			err = keepErr
		}
		active.Finish(ctx, res, err)
	}()
	out, res, err = job.exec(ctx)
}

// keep stores what GetAiRun answers for a finished run.
func (s *ConnectServer) keep(ctx context.Context, runID string, job aiJob, out *aiv1.AiRun, runErr error) error {
	if runErr == nil {
		out.Status = runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", "")
	} else {
		cerr := new(connect.Error)
		if !errors.As(runErr, &cerr) {
			errors.As(runError(ctx, s.logger, runErr, job.apiKey, job.what), &cerr)
		}
		out = &aiv1.AiRun{Status: runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, reasonOf(cerr.Code()), cerr.Message())}
	}
	value, err := proto.Marshal(out)
	if err != nil {
		return err
	}
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	return s.results.Put(storeCtx, runID, value, ResultTTL)
}

func runStatus(phase commonv1.ResourcePhase, reason, message string) *commonv1.ResourceStatus {
	return &commonv1.ResourceStatus{Phase: phase, Reason: reason, Message: message}
}

// reasonOf renders a code as a status reason: resource_exhausted becomes
// ResourceExhausted.
func reasonOf(code connect.Code) string {
	var b strings.Builder
	for _, word := range strings.Split(code.String(), "_") {
		if word != "" {
			b.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return b.String()
}

// GetAiRun returns a run to the principal who started it.
func (s *ConnectServer) GetAiRun(ctx context.Context, req *aiv1.GetAiRunRequest) (*aiv1.AiRun, error) {
	if s.results == nil || s.runReader == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ai: runs are not configured")
	}
	msg := req
	if err := s.requirePermission(ctx, msg.GetProjectId(), PermissionUse); err != nil {
		return nil, err
	}
	if _, err := uuid.Parse(msg.GetAiRunId()); err != nil {
		return nil, invalid("run_id must be a UUID")
	}
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	notFound := connect.NewError(connect.CodeNotFound, "ai: run not found")
	run, err := s.runReader.Get(ctx, msg.GetAiRunId())
	if errors.Is(err, airepo.ErrNotFound) {
		return nil, notFound
	}
	if err != nil {
		return nil, storeError(ctx, s.logger, "get run", err)
	}
	// Someone else's run looks like no run at all.
	if run.ProjectID != msg.GetProjectId() || run.OnBehalfOf != c.Principal.ID ||
		(run.Feature != FeatureAnalyzeFailure && run.Feature != FeatureDesignArchitecture) {
		return nil, notFound
	}
	out := &aiv1.AiRun{}
	value, kept, err := s.results.Get(ctx, run.ID)
	if err == nil && kept {
		err = proto.Unmarshal(value, out)
	}
	if err != nil {
		s.logger.ErrorContext(ctx, "ai: read result failed", "run_id", run.ID, "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "ai: the result cannot be read now")
	}
	if !kept {
		out.Status = s.statusOfRow(run)
	}
	out.AiRunId, out.ProjectId, out.Feature = run.ID, run.ProjectID, run.Feature
	return out, nil
}

// statusOfRow is the status of a run nothing is kept for: still running, lost
// with its process, or finished longer ago than results are kept.
func (s *ConnectServer) statusOfRow(run airepo.Run) *commonv1.ResourceStatus {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	switch run.Status {
	case airepo.RunRunning:
		if now().Sub(run.StartedAt) > interruptedAfter {
			return runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, reasonInterrupted, "ai: the run was interrupted; start it again")
		}
		return runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, reasonRunning, "")
	case airepo.RunSucceeded:
		return runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, reasonResultExpired, "ai: the result is no longer kept; start the run again")
	default:
		return runStatus(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "RunFailed", "ai: the run failed; why is no longer kept")
	}
}
