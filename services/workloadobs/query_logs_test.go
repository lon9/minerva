package workloadobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	workloadobsv1 "github.com/lon9/minerva/proto/paas/workloadobs/v1"
	"github.com/lon9/minerva/services/workloadobs"
)

func queryLogsRequest() *workloadobsv1.QueryWorkloadLogsRequest {
	return &workloadobsv1.QueryWorkloadLogsRequest{
		ProjectId: projA, EnvironmentId: envID,
		WorkloadKind: workloadobsv1.WorkloadKind_WORKLOAD_KIND_APPLICATION, WorkloadId: appID,
	}
}

func queryLogs(h *harness, req *workloadobsv1.QueryWorkloadLogsRequest) (*workloadobsv1.QueryWorkloadLogsResponse, error) {
	resp, err := h.client.QueryWorkloadLogs(context.Background(), req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func TestQueryWorkloadLogs_returnsTheSameLinesAsTheStreamWithAPinnedFilter(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.lines = []workloadobs.LogLine{{Time: now.Add(-time.Minute), Pod: "api-1", Container: "app", Message: "boom"}}

	// Act
	resp, err := queryLogs(h, queryLogsRequest())

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetEntries(), 1)
	require.Equal(t, "boom", resp.GetEntries()[0].GetMessage())
	require.Equal(t, "api-1", resp.GetEntries()[0].GetPod())
	require.Equal(t, []string{"c2"}, h.logs.clusters)
	require.Equal(t, `namespace:="env-`+envID+`" workload_kind:="application" workload_id:="`+appID+`"`, h.logs.queries[0].Filter)
	require.Equal(t, 100, h.logs.queries[0].Limit)
	require.Equal(t, "workloadobs.logs.read", h.authz.GotPermissionKey)
	require.Empty(t, h.logs.tails, "a unary query never tails")
}

func TestQueryWorkloadLogs_deniesBeforeTouchingTheEnvironmentOrTheBackend(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.authz.Allowed = false

	// Act
	_, err := queryLogs(h, queryLogsRequest())

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, *h.lookups, "an unauthorised caller must not learn which environments exist")
	require.Empty(t, h.logs.queries)
}

func TestQueryWorkloadLogs_anEnvironmentOfAnotherProjectIsRefusedWithoutReadingLogs(t *testing.T) {
	// Arrange
	h := newHarness(t)
	req := queryLogsRequest()
	req.EnvironmentId = "0198f1a2-7b3c-7d4e-8f50-bbbbbbbbbbbb" // exists, but not in projA

	// Act
	_, err := queryLogs(h, req)

	// Assert
	require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	require.Empty(t, h.logs.queries)
}

func TestQueryWorkloadLogs_failsClosedWhenTheAuthzCheckFails(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.authz.Err = errors.New("authz down")

	// Act
	_, err := queryLogs(h, queryLogsRequest())

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Empty(t, h.logs.queries)
}

func TestQueryWorkloadLogs_rejectsInvalidArgumentsBeforeTheBackend(t *testing.T) {
	cases := map[string]func(*workloadobsv1.QueryWorkloadLogsRequest){
		"unspecified kind": func(r *workloadobsv1.QueryWorkloadLogsRequest) { r.WorkloadKind = 0 },
		"bad workload id":  func(r *workloadobsv1.QueryWorkloadLogsRequest) { r.WorkloadId = `a" or 1` },
		"bad pod":          func(r *workloadobsv1.QueryWorkloadLogsRequest) { r.Pod = "Not A Pod" },
		"range too wide": func(r *workloadobsv1.QueryWorkloadLogsRequest) {
			r.StartTime = timestamppb.New(now.Add(-48 * time.Hour))
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness(t)
			req := queryLogsRequest()
			mutate(req)

			// Act
			_, err := queryLogs(h, req)

			// Assert
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
			require.Empty(t, h.logs.queries)
		})
	}
}

func TestQueryWorkloadLogs_clampsTheLimitToTheMaximum(t *testing.T) {
	// Arrange
	h := newHarness(t)
	req := queryLogsRequest()
	req.Limit = 5_000_000

	// Act
	_, err := queryLogs(h, req)

	// Assert
	require.NoError(t, err)
	require.Equal(t, 1000, h.logs.queries[0].Limit)
}

func TestQueryWorkloadLogs_aBackendOutageIsUnavailableWithoutLeakingDetail(t *testing.T) {
	// Arrange
	h := newHarness(t)
	h.logs.err = errors.Join(workloadobs.ErrBackendUnavailable, errors.New("dial tcp 10.0.0.7:6443: refused"))

	// Act
	_, err := queryLogs(h, queryLogsRequest())

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
	require.NotContains(t, err.Error(), "10.0.0.7")
}
