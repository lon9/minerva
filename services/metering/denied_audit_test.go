package metering_test

import (
	"context"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditlogtest"
	"github.com/lon9/minerva/pkg/authztest"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/services/metering"
)

const deniedAuditProject = "0b9d7c1e-3f55-4a0e-9d41-6c1f2a7e8b10"

func TestServer_RecordsADeniedEventWhenTheCallerLacksTheUsagePermission(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	s := metering.NewServer(&fakeUsage{}, authztest.NewDenyAllPermissionChecker(), metering.WithAuditRecorder(rec))
	req := usageRequest()
	req.ProjectId = deniedAuditProject

	// Act
	_, err := s.GetProjectUsage(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Len(t, rec.Events, 1)
	require.Equal(t, auditlog.OutcomeDenied, rec.Events[0].Outcome)
	require.Equal(t, deniedAuditProject, rec.Events[0].ProjectID)
	require.Equal(t, metering.PermissionUsageRead, rec.Events[0].Action)
}

func TestServer_RecordsNothingWhenTheUsageQueryIsAllowed(t *testing.T) {
	// Arrange
	rec := &auditlogtest.Recorder{}
	s := metering.NewServer(&fakeUsage{}, authztest.NewAllowAllPermissionChecker(), metering.WithAuditRecorder(rec))
	req := &meteringv1.ListMetersRequest{ProjectId: deniedAuditProject}

	// Act
	_, _ = s.ListMeters(connecttest.WithRequest(t, context.Background(), withCaller(req)))

	// Assert
	require.Empty(t, rec.Events)
}
