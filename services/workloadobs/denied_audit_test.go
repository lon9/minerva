package workloadobs_test

import (
	"context"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/services/workloadobs"
)

const deniedAuditProject = "0b9d7c1e-3f55-4a0e-9d41-6c1f2a7e8b10"

func TestGetWorkloadLogs_recordsADeniedEventWhenTheCallerLacksThePermission(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	h := newHarness(t, workloadobs.WithAuditRecorder(rec))
	h.authz.Allowed = false

	// Act
	req := logsRequest()
	req.ProjectId = deniedAuditProject
	_, err := collectLogs(context.Background(), h, req)

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Len(t, rec.Events, 1)
	require.Equal(t, auditlog.OutcomeDenied, rec.Events[0].Outcome)
	require.Equal(t, deniedAuditProject, rec.Events[0].ProjectID)
	require.Equal(t, workloadobs.PermissionLogsRead, rec.Events[0].Action)
}
