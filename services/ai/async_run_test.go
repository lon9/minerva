package ai_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/llm"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/services/ai"
)

type fakeResults struct {
	mu     sync.Mutex
	values map[string][]byte
	ttl    time.Duration
	putErr error
}

func (f *fakeResults) Put(_ context.Context, id string, v []byte, ttl time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.putErr != nil {
		return f.putErr
	}
	if f.values == nil {
		f.values = map[string][]byte{}
	}
	f.values[id], f.ttl = v, ttl
	return nil
}

func (f *fakeResults) Get(_ context.Context, id string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.values[id]
	return v, ok, nil
}

func (a *analyzeFixture) getRun(t testing.TB, principal, id string) (*aiv1.AiRun, error) {
	resp, err := a.srv.GetAiRun(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiRunRequest{ProjectId: a.project, AiRunId: id}, principal, false)))
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// finished waits for the started run and reads it, turning a FAILED status
// back into the error a caller of the run would report.
func (a *analyzeFixture) finished(t testing.TB, started *aiv1.AiRun) (*aiv1.AiRun, error) {
	a.srv.Wait()
	run, err := a.getRun(t, "u1", started.GetAiRunId())
	if err != nil {
		return nil, err
	}
	if run.GetStatus().GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_FAILED {
		return run, nil
	}
	for code := connect.CodeCanceled; code <= connect.CodeUnauthenticated; code++ {
		if strings.EqualFold(strings.ReplaceAll(code.String(), "_", ""), run.GetStatus().GetReason()) {
			return nil, connect.NewError(code, run.GetStatus().GetMessage())
		}
	}
	return nil, errors.New(run.GetStatus().GetReason())
}

func startedAnalysis(t *testing.T) (*analyzeFixture, *aiv1.AiRun) {
	t.Helper()
	a := newAnalyzeFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: analysisJSON}}
	req := userReq(a.releaseTarget(), "u1", false)
	connecttest.Header(req).Set("Authorization", "Bearer t")
	resp, err := a.srv.AnalyzeFailure(connecttest.WithRequest(t, context.Background(), req))
	require.NoError(t, err)
	return a, resp
}

func TestAnalyzeFailureReturnsARunningRunAtOnce(t *testing.T) {
	a, run := startedAnalysis(t)
	defer a.srv.Wait()

	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, run.GetStatus().GetPhase())
	require.NotEmpty(t, run.GetAiRunId())
}

func TestGetAiRunReturnsTheKeptResult(t *testing.T) {
	a, started := startedAnalysis(t)
	a.srv.Wait()

	run, err := a.getRun(t, "u1", started.GetAiRunId())

	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, run.GetStatus().GetPhase())
	require.NotEmpty(t, run.GetAnalysis().GetSummary())
	require.Equal(t, ai.ResultTTL, a.results.ttl)
}

func TestGetAiRunHidesSomeoneElsesRun(t *testing.T) {
	a, started := startedAnalysis(t)
	a.srv.Wait()

	_, other := a.getRun(t, "u2", started.GetAiRunId())
	_, missing := a.getRun(t, "u1", uuid.New().String())

	require.Equal(t, connect.CodeNotFound, connect.CodeOf(other))
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(missing))
}

// A result that is gone must not read as a run that is gone: a waiter would
// report the run deleted.
func TestGetAiRunKeepsTheStatusOfAnExpiredResult(t *testing.T) {
	a, started := startedAnalysis(t)
	a.srv.Wait()
	a.results.values = nil

	run, err := a.getRun(t, "u1", started.GetAiRunId())

	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, run.GetStatus().GetPhase())
	require.Equal(t, "ResultExpired", run.GetStatus().GetReason())
	require.Nil(t, run.GetAnalysis())
}

func TestARunWhoseResultCannotBeKeptIsFailed(t *testing.T) {
	a := newAnalyzeFixture(t, []string{ai.PermissionUse})
	a.seedCredential(t)
	a.llm.responses = []*llm.Response{{Text: analysisJSON}}
	a.results.putErr = errors.New("valkey down")
	req := userReq(a.releaseTarget(), "u1", false)
	connecttest.Header(req).Set("Authorization", "Bearer t")

	_, err := a.srv.AnalyzeFailure(connecttest.WithRequest(t, context.Background(), req))
	require.NoError(t, err)
	a.srv.Wait()

	require.Equal(t, airepo.RunFailed, a.runs.finished[fakeRunID].Status)
}
