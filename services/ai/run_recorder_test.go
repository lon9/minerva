package ai_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/llm"
	"github.com/lon9/minerva/services/ai"
	"github.com/lon9/minerva/services/ai/agent"
)

type fakeRunStore struct {
	mu          sync.Mutex
	started     []airepo.Run
	finished    map[string]airepo.RunOutcome
	finishCtxOK bool
	startErr    error
	finishErr   error
}

func (s *fakeRunStore) Start(_ context.Context, r airepo.Run) (airepo.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startErr != nil {
		return airepo.Run{}, s.startErr
	}
	r.ID = fakeRunID
	s.started = append(s.started, r)
	return r, nil
}

func (s *fakeRunStore) Finish(ctx context.Context, id string, o airepo.RunOutcome, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.finishCtxOK = ctx.Err() == nil
	if s.finishErr != nil {
		return s.finishErr
	}
	if s.finished == nil {
		s.finished = map[string]airepo.RunOutcome{}
	}
	s.finished[id] = o
	return nil
}

const fakeRunID = "00000000-0000-4000-8000-000000000001"

func (s *fakeRunStore) Get(_ context.Context, id string) (airepo.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.started {
		if r.ID != id {
			continue
		}
		r.Status, r.StartedAt = airepo.RunRunning, time.Now()
		if o, ok := s.finished[id]; ok {
			r.Status, r.ErrorCode = o.Status, o.ErrorCode
		}
		return r, nil
	}
	return airepo.Run{}, airepo.ErrNotFound
}

var runInfo = ai.RunInfo{
	ProjectID: "11111111-1111-1111-1111-111111111111", Feature: "analyze_failure",
	CredentialID: "cred-1", Provider: "anthropic", Model: "smart-m",
}

func okResult() *agent.Result {
	return &agent.Result{
		Steps: 3, Usage: llm.Usage{InputTokens: 800, OutputTokens: 90},
		Masked: map[agent.MaskCategory]int{agent.MaskEmail: 2},
	}
}

func newRecorder(store *fakeRunStore, rec auditlog.Recorder) *ai.RunRecorder {
	return ai.NewRunRecorder(store, rec, func() time.Time { return time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC) })
}

func TestRunRecorder_SuccessRecordsRunAndAuditEvent(t *testing.T) {
	// Arrange
	store, audit := &fakeRunStore{}, &captureRecorder{}

	// Act
	res, err := newRecorder(store, audit).Execute(userCtx(t, context.Background()), runInfo,
		func(context.Context) (*agent.Result, error) { return okResult(), nil })

	// Assert
	require.NoError(t, err)
	require.Equal(t, 3, res.Steps)
	require.Equal(t, airepo.Run{
		ID: fakeRunID, ProjectID: runInfo.ProjectID, Feature: "analyze_failure", OnBehalfOf: "u1",
		CredentialID: "cred-1",
	}, store.started[0])
	require.Equal(t, airepo.RunOutcome{Status: airepo.RunSucceeded, Steps: 3, InputTokens: 800, OutputTokens: 90}, store.finished[fakeRunID])
	require.Len(t, audit.events, 1)
	e := audit.events[0]
	require.Equal(t, "ai.runs.complete", e.Action)
	require.Equal(t, "ai_run", e.ResourceType)
	require.Equal(t, fakeRunID, e.ResourceID)
	require.Equal(t, runInfo.ProjectID, e.ProjectID)
	require.Equal(t, auditlog.ActorUser, e.ActorType)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	meta := auditMeta(t, e)
	require.Equal(t, "analyze_failure", meta["feature"])
	require.Equal(t, "anthropic", meta["provider"])
	require.Equal(t, "smart-m", meta["model"])
	require.Equal(t, "u1", meta["on_behalf_of"])
	require.EqualValues(t, 800, meta["input_tokens"])
	require.EqualValues(t, 90, meta["output_tokens"])
	require.EqualValues(t, 3, meta["steps"])
	require.Equal(t, "succeeded", meta["status"])
	require.Equal(t, []any{"email"}, meta["masked_categories"])
}

func TestRunRecorder_ErrorsMapToStatusAndErrorCode(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus string
		wantCode   string
	}{
		{"step or token budget", agent.ErrLimitExceeded, airepo.RunLimitExceeded, "run_budget"},
		{"daily hard limit", agent.ErrDailyLimitExceeded, airepo.RunLimitExceeded, "daily_limit"},
		{"canceled", context.Canceled, airepo.RunFailed, "canceled"},
		{"other", errors.New("boom sk-secret"), airepo.RunFailed, "error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			store, audit := &fakeRunStore{}, &captureRecorder{}
			partial := &agent.Result{Steps: 2, Usage: llm.Usage{InputTokens: 10, OutputTokens: 5}}

			// Act
			res, err := newRecorder(store, audit).Execute(userCtx(t, context.Background()), runInfo,
				func(context.Context) (*agent.Result, error) { return partial, tc.err })

			// Assert
			require.ErrorIs(t, err, tc.err)
			require.Same(t, partial, res)
			require.Equal(t, airepo.RunOutcome{
				Status: tc.wantStatus, Steps: 2, InputTokens: 10, OutputTokens: 5, ErrorCode: tc.wantCode,
			}, store.finished[fakeRunID])
			require.Equal(t, auditlog.OutcomeError, audit.events[0].Outcome)
			require.Equal(t, tc.wantCode, auditMeta(t, audit.events[0])["error_code"])
			require.NotContains(t, audit.events[0].Metadata, "sk-secret", "raw error text must not reach the audit log")
		})
	}
}

func TestRunRecorder_CanceledRunIsStillFinished(t *testing.T) {
	// Arrange
	store := &fakeRunStore{}
	ctx, cancel := context.WithCancel(context.Background())

	// Act
	_, err := newRecorder(store, nil).Execute(userCtx(t, ctx), runInfo,
		func(context.Context) (*agent.Result, error) { cancel(); return &agent.Result{}, ctx.Err() })

	// Assert
	require.ErrorIs(t, err, context.Canceled)
	require.True(t, store.finishCtxOK, "finish must use a context that survives cancellation")
	require.Equal(t, airepo.RunFailed, store.finished[fakeRunID].Status)
}

func TestRunRecorder_StartFailureDoesNotRunTheWork(t *testing.T) {
	// Arrange
	store := &fakeRunStore{startErr: errors.New("db down")}
	called := false

	// Act
	_, err := newRecorder(store, nil).Execute(userCtx(t, context.Background()), runInfo,
		func(context.Context) (*agent.Result, error) { called = true; return okResult(), nil })

	// Assert
	require.Error(t, err)
	require.False(t, called)
}

func TestRunRecorder_RequestWithoutCallerDoesNotRunTheWork(t *testing.T) {
	// Arrange
	store := &fakeRunStore{}
	called := false

	// Act
	_, err := newRecorder(store, nil).Execute(context.Background(), runInfo,
		func(context.Context) (*agent.Result, error) { called = true; return okResult(), nil })

	// Assert
	require.Error(t, err)
	require.False(t, called)
	require.Empty(t, store.started)
}

func TestRunRecorder_FinishFailureDoesNotChangeTheResult(t *testing.T) {
	// Arrange
	store := &fakeRunStore{finishErr: errors.New("db down")}

	// Act
	res, err := newRecorder(store, nil).Execute(userCtx(t, context.Background()), runInfo,
		func(context.Context) (*agent.Result, error) { return okResult(), nil })

	// Assert
	require.NoError(t, err)
	require.Equal(t, 3, res.Steps)
}

func TestRunRecorder_NilAuditRecorderRecordsNothing(t *testing.T) {
	// Arrange
	store := &fakeRunStore{}

	// Act
	_, err := newRecorder(store, nil).Execute(userCtx(t, context.Background()), runInfo,
		func(context.Context) (*agent.Result, error) { return okResult(), nil })

	// Assert
	require.NoError(t, err)
	require.Contains(t, store.finished, fakeRunID)
}

func TestRunRecorder_PanicInWorkIsStillFinishedOnceAndRepanics(t *testing.T) {
	// Arrange
	store, audit := &fakeRunStore{}, &captureRecorder{}

	// Act
	call := func() {
		_, _ = newRecorder(store, audit).Execute(userCtx(t, context.Background()), runInfo,
			func(context.Context) (*agent.Result, error) { panic("tool exploded") })
	}

	// Assert
	require.PanicsWithValue(t, "tool exploded", call)
	require.Equal(t, airepo.RunFailed, store.finished[fakeRunID].Status)
	require.Equal(t, "error", store.finished[fakeRunID].ErrorCode)
	require.Len(t, audit.events, 1)
	require.Equal(t, auditlog.OutcomeError, audit.events[0].Outcome)
}

// userCtx is ctx made into the context of a call by user u1.
func userCtx(t *testing.T, ctx context.Context) context.Context {
	t.Helper()
	return connecttest.ContextFor(t, ctx, userReq(&struct{}{}, "u1", false))
}
