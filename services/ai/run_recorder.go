package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/services/ai/agent"
)

const (
	auditActionRunComplete = "ai.runs.complete"
	auditResourceRun       = "ai_run"

	// finishTimeout bounds recording a run's outcome after the caller's context
	// is gone (cancelled or timed out), so such runs are not left "running".
	finishTimeout = 5 * time.Second
)

// Error codes stored in ai_runs.error_code. They are fixed strings: raw error
// text can carry provider output or key fragments and never reaches the row or
// the audit event.
const (
	runErrBudget     = "run_budget"
	runErrDailyLimit = "daily_limit"
	runErrCanceled   = "canceled"
	runErrOther      = "error"
)

// RunStore is the slice of airepo.RunRepository the recorder needs.
type RunStore interface {
	Start(ctx context.Context, run airepo.Run) (airepo.Run, error)
	Finish(ctx context.Context, id string, outcome airepo.RunOutcome, at time.Time) error
}

var _ RunStore = (*airepo.RunRepository)(nil)

// RunInfo describes a run apart from who requested it.
type RunInfo struct {
	ProjectID    string
	Feature      string
	CredentialID string
	Provider     string
	Model        string
}

// RunRecorder wraps one agent run: it writes the ai_runs row before the work
// starts, finishes it with the outcome, and emits one audit event with the
// feature, provider, model, token counts, and on_behalf_of.
type RunRecorder struct {
	store RunStore
	audit auditlog.Recorder
	now   func() time.Time
}

// NewRunRecorder returns a recorder. A nil audit records no audit events; a nil
// now uses time.Now.
func NewRunRecorder(store RunStore, audit auditlog.Recorder, now func() time.Time) *RunRecorder {
	if now == nil {
		now = time.Now
	}
	return &RunRecorder{store: store, audit: audit, now: now}
}

// ActiveRun is a run that has been recorded as started. Finish must be called
// on it exactly once.
type ActiveRun struct {
	ID     string
	r      *RunRecorder
	caller caller.Caller
	info   RunInfo
}

// Begin records the start of a run. The caller comes from the request headers
// (on_behalf_of is the principal). Without a caller or a stored row no work may
// run, so no model call goes unrecorded.
func (r *RunRecorder) Begin(ctx context.Context, info RunInfo) (*ActiveRun, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, "caller identity required")
	}
	run, err := r.store.Start(ctx, airepo.Run{
		ProjectID: info.ProjectID, Feature: info.Feature, OnBehalfOf: c.Principal.ID,
		CredentialID: info.CredentialID,
	})
	if err != nil {
		return nil, fmt.Errorf("ai: start run: %w", err)
	}
	return &ActiveRun{ID: run.ID, r: r, caller: c, info: info}, nil
}

// Finish records the outcome and emits the run's audit event.
func (a *ActiveRun) Finish(ctx context.Context, res *agent.Result, workErr error) {
	a.r.finish(ctx, a.caller, a.info, a.ID, res, workErr)
}

// Execute runs work between Begin and Finish. work's result and error are
// returned unchanged; a failure to record the outcome is logged only.
func (r *RunRecorder) Execute(
	ctx context.Context, info RunInfo,
	work func(ctx context.Context) (*agent.Result, error),
) (*agent.Result, error) {
	run, err := r.Begin(ctx, info)
	if err != nil {
		return nil, err
	}
	var res *agent.Result
	var workErr error
	finished := false
	// A panic in work must still finish the row and emit the audit event, or
	// the run stays 'running' and its spend goes unrecorded. The panic is then
	// propagated unchanged.
	defer func() {
		if !finished {
			run.Finish(ctx, res, errRunPanicked)
		}
	}()
	res, workErr = work(ctx)
	finished = true
	run.Finish(ctx, res, workErr)
	return res, workErr
}

// errRunPanicked is the error recorded for a run whose work panicked.
var errRunPanicked = errors.New("ai: run panicked")

// finish writes the run's outcome and its audit event. A failure to record is
// logged only. It uses a context that survives cancellation of ctx.
func (r *RunRecorder) finish(
	ctx context.Context, c caller.Caller, info RunInfo, runID string, res *agent.Result, workErr error,
) {
	outcome := outcomeOf(res, workErr)
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err := r.store.Finish(finishCtx, runID, outcome, r.now()); err != nil {
		slog.WarnContext(finishCtx, "ai: finish run failed", "run_id", runID, "error", err)
	}
	r.recordAudit(finishCtx, c, info, runID, outcome, res)
}

// outcomeOf maps a run's result to the ai_runs outcome. Token counts come from
// the partial result even when the run failed, since they were still spent.
func outcomeOf(res *agent.Result, err error) airepo.RunOutcome {
	var o airepo.RunOutcome
	if res != nil {
		o.Steps = res.Steps
		o.InputTokens = int64(res.Usage.InputTokens)
		o.OutputTokens = int64(res.Usage.OutputTokens)
	}
	switch {
	case err == nil:
		o.Status = airepo.RunSucceeded
	case errors.Is(err, agent.ErrLimitExceeded):
		o.Status, o.ErrorCode = airepo.RunLimitExceeded, runErrBudget
	case errors.Is(err, agent.ErrDailyLimitExceeded):
		o.Status, o.ErrorCode = airepo.RunLimitExceeded, runErrDailyLimit
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		o.Status, o.ErrorCode = airepo.RunFailed, runErrCanceled
	default:
		o.Status, o.ErrorCode = airepo.RunFailed, runErrOther
	}
	return o
}

func (r *RunRecorder) recordAudit(
	ctx context.Context, c caller.Caller, info RunInfo, runID string, o airepo.RunOutcome, res *agent.Result,
) {
	if r.audit == nil {
		return
	}
	outcome := auditlog.OutcomeSuccess
	if o.Status != airepo.RunSucceeded {
		outcome = auditlog.OutcomeError
	}
	fields := map[string]any{
		"feature": info.Feature, "provider": info.Provider, "model": info.Model,
		"on_behalf_of": c.Principal.ID, "status": o.Status, "steps": o.Steps,
		"input_tokens": o.InputTokens, "output_tokens": o.OutputTokens,
	}
	if o.ErrorCode != "" {
		fields["error_code"] = o.ErrorCode
	}
	if res != nil && len(res.Masked) > 0 {
		cats := make([]string, 0, len(res.Masked))
		for cat := range res.Masked {
			cats = append(cats, string(cat))
		}
		sort.Strings(cats)
		fields["masked_categories"] = cats
	}
	meta, err := json.Marshal(fields)
	if err != nil {
		meta = nil
	}
	r.audit.Record(ctx, auditlog.Event{
		ProjectID:    info.ProjectID,
		ActorType:    auditcaller.ActorType(c),
		ActorID:      c.Principal.ID,
		Action:       auditActionRunComplete,
		ResourceType: auditResourceRun,
		ResourceID:   runID,
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(string(meta), c.ClientID),
	})
}
