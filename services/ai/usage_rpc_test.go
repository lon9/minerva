package ai_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
	"uuid"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/airepo"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai"
)

type fakeUsageReader struct {
	rows       []airepo.DailyUsage
	err        error
	calls      int
	gotProject string
	gotFrom    time.Time
	gotTo      time.Time
}

func (f *fakeUsageReader) ListByProject(_ context.Context, projectID string, from, to time.Time) ([]airepo.DailyUsage, error) {
	f.calls++
	f.gotProject, f.gotFrom, f.gotTo = projectID, from, to
	return f.rows, f.err
}

var usageNow = time.Date(2026, 10, 31, 15, 4, 5, 0, time.UTC)

func newUsageServer(t *testing.T, allow []string, reader *fakeUsageReader) (*ai.ConnectServer, *fakeChecker) {
	t.Helper()
	f := newFixture(t, allow, nil)
	core := ai.NewCredentialCore(f.store, f.keyring, testPolicy(), f.verify)
	srv := ai.NewConnectServer(core, f.checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithUsageReader(reader, func() time.Time { return usageNow }))
	return srv, f.checker
}

func getUsage(t testing.TB, srv *ai.ConnectServer, projectID string, days int32) (*aiv1.GetAiUsageResponse, error) {
	resp, err := srv.GetAiUsage(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiUsageRequest{ProjectId: projectID, Days: days}, "u1", false)))
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func TestGetAiUsage_DeniedWithoutUsageReadPermission(t *testing.T) {
	// Arrange: ai.models.use and credential read are not enough to see usage.
	reader := &fakeUsageReader{}
	srv, _ := newUsageServer(t, []string{ai.PermissionUse, ai.PermissionCredentialsRead}, reader)

	// Act
	_, err := getUsage(t, srv, uuid.New().String(), 0)

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Zero(t, reader.calls, "an unauthorized caller must not reach the store")
}

func TestGetAiUsage_DeniedWhenPermissionCheckFails(t *testing.T) {
	reader := &fakeUsageReader{}
	srv, checker := newUsageServer(t, []string{ai.PermissionUsageRead}, reader)
	checker.err = errors.New("iam down")

	_, err := getUsage(t, srv, uuid.New().String(), 0)

	require.Error(t, err)
	require.NotEqual(t, connect.CodeOf(err), connect.Code(0))
	require.Zero(t, reader.calls)
}

func TestGetAiUsage_RejectsBadInput(t *testing.T) {
	reader := &fakeUsageReader{}
	srv, _ := newUsageServer(t, []string{ai.PermissionUsageRead}, reader)

	_, err := getUsage(t, srv, "not-a-uuid", 0)
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = getUsage(t, srv, uuid.New().String(), -1)
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = getUsage(t, srv, uuid.New().String(), 91)
	requireCode(t, err, connect.CodeInvalidArgument)
	require.Zero(t, reader.calls)
}

func TestGetAiUsage_UnimplementedWithoutReader(t *testing.T) {
	f := newFixture(t, []string{ai.PermissionUsageRead}, nil)

	_, err := getUsage(t, f.srv, uuid.New().String(), 0)

	requireCode(t, err, connect.CodeUnimplemented)
}

func TestGetAiUsage_DefaultsToThirtyDaysEndingToday(t *testing.T) {
	reader := &fakeUsageReader{}
	srv, _ := newUsageServer(t, []string{ai.PermissionUsageRead}, reader)
	project := uuid.New().String()

	_, err := getUsage(t, srv, project, 0)

	require.NoError(t, err)
	require.Equal(t, project, reader.gotProject)
	require.Equal(t, time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), reader.gotFrom)
	require.Equal(t, time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), reader.gotTo)
}

func TestGetAiUsage_MergesCredentialsPerDayAndFeatureWithoutLeakingIDs(t *testing.T) {
	// Arrange: the project moved from its own key to the organization's, so
	// one day has rows under two credentials.
	d1 := time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC)
	d2 := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	reader := &fakeUsageReader{rows: []airepo.DailyUsage{
		{CredentialID: "c1", Feature: "analyze_failure", Date: d1, InputTokens: 10, OutputTokens: 5, Requests: 1},
		{CredentialID: "c2", Feature: "analyze_failure", Date: d1, InputTokens: 20, OutputTokens: 7, Requests: 2},
		{CredentialID: "c2", Feature: "chat", Date: d1, InputTokens: 1, OutputTokens: 1, Requests: 1},
		{CredentialID: "c2", Feature: "analyze_failure", Date: d2, InputTokens: 3, OutputTokens: 4, Requests: 1},
	}}
	srv, _ := newUsageServer(t, []string{ai.PermissionUsageRead}, reader)

	// Act
	got, err := getUsage(t, srv, uuid.New().String(), 7)

	// Assert
	require.NoError(t, err)
	require.Len(t, got.Days, 3)
	require.Equal(t, "analyze_failure", got.Days[0].Feature)
	require.Equal(t, d1, got.Days[0].DayStartTime.AsTime())
	require.EqualValues(t, 30, got.Days[0].InputTokens)
	require.EqualValues(t, 12, got.Days[0].OutputTokens)
	require.EqualValues(t, 3, got.Days[0].Requests)
	require.Equal(t, "chat", got.Days[1].Feature)
	require.Equal(t, d2, got.Days[2].DayStartTime.AsTime())
}

func TestGetAiUsage_StoreFailureIsInternalAndGeneric(t *testing.T) {
	reader := &fakeUsageReader{err: errors.New("pq: password=hunter2")}
	srv, _ := newUsageServer(t, []string{ai.PermissionUsageRead}, reader)

	_, err := getUsage(t, srv, uuid.New().String(), 0)

	requireCode(t, err, connect.CodeInternal)
	require.NotContains(t, err.Error(), "hunter2")
}
