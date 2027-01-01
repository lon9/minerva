package ai_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/airepo"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/secretbox"
	aiv1 "github.com/lon9/minerva/proto/paas/ai/v1"
	"github.com/lon9/minerva/services/ai"
)

// stubUsage satisfies ai.UsageReader with no rows.
type stubUsage struct{}

func (stubUsage) ListByProject(context.Context, string, time.Time, time.Time) ([]airepo.DailyUsage, error) {
	return nil, nil
}

func deniedAuditServer(t *testing.T, rec auditlog.Recorder, allow []string) *ai.ConnectServer {
	t.Helper()
	keyring, err := secretbox.NewKeyring("k1", map[string][]byte{"k1": []byte(strings.Repeat("k", 32))})
	require.NoError(t, err)
	checker := &fakeChecker{allow: map[string]bool{}}
	for _, k := range allow {
		checker.allow[k] = true
	}
	core := ai.NewCredentialCore(newMemStore(), keyring, testPolicy(), &fakeVerifier{})
	return ai.NewConnectServer(core, checker, fakeRoles{}, slog.New(slog.NewTextHandler(io.Discard, nil)),
		ai.WithAuditor(ai.NewCredentialAuditor(rec, uuid.NewString())),
		ai.WithUsageReader(stubUsage{}, nil),
	)
}

func TestConnectServer_RecordsADeniedEventWhenTheCallerLacksAProjectPermission(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	s := deniedAuditServer(t, rec, nil)
	projectID := uuid.NewString()

	// Act
	_, err := s.GetAiUsage(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiUsageRequest{ProjectId: projectID}, "u1", false)))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	var denied []auditlog.Event
	for _, e := range rec.Events {
		if e.Outcome == auditlog.OutcomeDenied {
			denied = append(denied, e)
		}
	}
	require.Len(t, denied, 1)
	require.Equal(t, projectID, denied[0].ProjectID)
	require.Equal(t, ai.PermissionUsageRead, denied[0].Action)
}

func TestConnectServer_RecordsADeniedEventForAProjectCredentialWrite(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	s := deniedAuditServer(t, rec, []string{ai.PermissionCredentialsRead})
	projectID := uuid.NewString()

	// Act
	_, err := s.CreateAiCredential(connecttest.WithRequest(t, context.Background(), userReq(createProjectReq(projectID), "u1", false)))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Len(t, rec.Events, 1)
	require.Equal(t, auditlog.OutcomeDenied, rec.Events[0].Outcome)
	require.Equal(t, projectID, rec.Events[0].ProjectID)
}

func TestConnectServer_RecordsNothingWhenAllowed(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	s := deniedAuditServer(t, rec, []string{ai.PermissionUsageRead})

	// Act
	_, _ = s.GetAiUsage(connecttest.WithRequest(t, context.Background(), userReq(&aiv1.GetAiUsageRequest{ProjectId: uuid.NewString()}, "u1", false)))

	// Assert
	for _, e := range rec.Events {
		require.NotEqual(t, auditlog.OutcomeDenied, e.Outcome)
	}
}
