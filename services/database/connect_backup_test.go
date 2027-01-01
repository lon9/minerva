package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/services/database"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// keyedChecker allows only the permission keys it holds, and remembers every key it was asked.
type keyedChecker struct {
	allowed map[string]bool
	asked   []string
}

func allowing(keys ...string) *keyedChecker {
	c := &keyedChecker{allowed: map[string]bool{}}
	for _, k := range keys {
		c.allowed[k] = true
	}
	return c
}

func (c *keyedChecker) CheckPermission(_ context.Context, in *iamv1.CheckPermissionRequest, _ ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error) {
	c.asked = append(c.asked, in.GetPermissionKey())
	return &iamv1.CheckPermissionResponse{Allowed: c.allowed[in.GetPermissionKey()]}, nil
}

func TestServer_BackupRPCs_AreDeniedWithoutThePermissionBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*database.Server) error
	}{
		{"ListBackups", "database.databases.read", func(s *database.Server) error {
			_, err := s.ListBackups(connecttest.WithRequest(t, ctx, withCaller(&databasev1.ListBackupsRequest{ProjectId: testProject})))
			return err
		}},
		{"TriggerBackup", "database.backups.create", func(s *database.Server) error {
			_, err := s.TriggerBackup(connecttest.WithRequest(t, ctx, withCaller(&databasev1.TriggerBackupRequest{ProjectId: testProject})))
			return err
		}},
		{"ListRestorePoints", "database.databases.read", func(s *database.Server) error {
			_, err := s.ListRestorePoints(connecttest.WithRequest(t, ctx, withCaller(&databasev1.ListRestorePointsRequest{ProjectId: testProject})))
			return err
		}},
		{"GetUsage", "database.databases.read", func(s *database.Server) error {
			_, err := s.GetUsage(connecttest.WithRequest(t, ctx, withCaller(&databasev1.GetUsageRequest{ProjectId: testProject})))
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name+" is denied without the permission", func(t *testing.T) {
			// Arrange
			ops := &fakeOps{db: sampleDatabase()}
			authz := authztest.NewDenyAllPermissionChecker()

			// Act
			err := tc.call(database.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls)
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID)
		})
		t.Run(tc.name+" is denied when the permission check itself fails", func(t *testing.T) {
			// Arrange
			ops := &fakeOps{db: sampleDatabase()}

			// Act
			err := tc.call(database.NewServer(ops, &authztest.FakePermissionChecker{Err: errors.New("iam down")}))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls)
		})
	}
}

func TestServer_CreateDatabase_RestoreNeedsTheRestorePermissionToo(t *testing.T) {
	// Arrange: the caller may create Databases but not restore one
	ops := &fakeOps{db: sampleDatabase()}
	authz := allowing("database.databases.create")
	s := database.NewServer(ops, authz)

	// Act
	_, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "restored",
		RestoreFrom: &databasev1.RestoreFrom{DatabaseId: dbID(1)},
	})))

	// Assert
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	require.Zero(t, ops.calls, "nothing is created")
	require.Contains(t, authz.asked, "database.databases.restore")
}

func TestServer_CreateDatabase_WithoutRestoreFromNeverAsksForRestore(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	authz := allowing("database.databases.create")

	// Act
	_, err := database.NewServer(ops, authz).CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "plain",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, []string{"database.databases.create"}, authz.asked)
	require.Nil(t, ops.gotCreate.RestoreFrom)
}

func TestServer_CreateDatabase_ForwardsTheRestoreSourceAndAuditsTheRestore(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	rec := &captureRecorder{}
	s := database.NewServer(ops, allowing("database.databases.create", "database.databases.restore"), database.WithAuditRecorder(rec))
	target := time.Date(2026, 10, 17, 3, 0, 0, 0, time.UTC)

	// Act
	_, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "restored",
		RestoreFrom: &databasev1.RestoreFrom{DatabaseId: dbID(7), TargetTime: timestamppb.New(target)},
	})))

	// Assert
	require.NoError(t, err)
	require.NotNil(t, ops.gotCreate.RestoreFrom)
	require.Equal(t, dbID(7), ops.gotCreate.RestoreFrom.DatabaseID)
	require.True(t, target.Equal(*ops.gotCreate.RestoreFrom.TargetTime))
	require.Len(t, rec.events, 2)
	require.Equal(t, "database.databases.create", rec.events[0].Action)
	restore := rec.events[1]
	require.Equal(t, "database.databases.restore", restore.Action)
	require.Equal(t, dbID(1), restore.ResourceID, "the new Database")
	require.Equal(t, dbID(7), metadataOf(t, restore)["restore_from_database_id"])
	require.Equal(t, "2026-10-17T03:00:00Z", metadataOf(t, restore)["target_time"])
}

func TestServer_CreateDatabase_NoTargetTimeMeansLatest(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "restored",
		RestoreFrom: &databasev1.RestoreFrom{DatabaseId: dbID(7)},
	})))

	// Assert
	require.NoError(t, err)
	require.Nil(t, ops.gotCreate.RestoreFrom.TargetTime)
}

func TestServer_ListBackups_ForwardsPagingAndConvertsEachBackup(t *testing.T) {
	// Arrange
	started, stopped := time.Unix(8000, 0).UTC(), time.Unix(8060, 0).UTC()
	ops := &fakeOps{next: "tok-2", backups: []database.Backup{
		{Name: "b-01", Phase: database.BackupCompleted, Manual: true, StartTime: &started, StopTime: &stopped},
		{Name: "b-02", Phase: database.BackupFailed, Error: "bucket not reachable"},
	}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListBackups(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ListBackupsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1), PageSize: 2, PageToken: "tok-1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, dbID(1)}, [3]string{ops.gotProject, ops.gotEnv, ops.gotID})
	require.Equal(t, 2, ops.gotPageSize)
	require.Equal(t, "tok-1", ops.gotToken)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
	first, second := resp.GetBackups()[0], resp.GetBackups()[1]
	require.Equal(t, "b-01", first.GetBackupId())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, first.GetStatus().GetPhase())
	require.True(t, first.GetManual())
	require.Equal(t, timestamppb.New(started), first.GetStartTime())
	require.Equal(t, timestamppb.New(stopped), first.GetStopTime())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, second.GetStatus().GetPhase())
	require.Equal(t, "bucket not reachable", second.GetStatus().GetMessage())
	require.Nil(t, second.GetStartTime())
}

func TestServer_TriggerBackup_ReturnsTheBackupAndIsAudited(t *testing.T) {
	// Arrange
	ops := &fakeOps{backup: database.Backup{Name: dbID(1) + "-manual-1", Phase: database.BackupPending, Manual: true}}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.TriggerBackup(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.TriggerBackupRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, dbID(1)+"-manual-1", resp.GetBackupId())
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resp.GetStatus().GetPhase())
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "database.backups.create", e.Action)
	require.Equal(t, dbID(1), e.ResourceID)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	require.Equal(t, dbID(1)+"-manual-1", metadataOf(t, e)["backup_id"])
}

func TestServer_ListRestorePoints_ConvertsTheWindow(t *testing.T) {
	// Arrange
	earliest, last := time.Unix(1000, 0).UTC(), time.Unix(5000, 0).UTC()
	ops := &fakeOps{points: database.RestorePoints{EarliestRecoveryPoint: &earliest, LastSuccessfulBackup: &last}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListRestorePoints(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ListRestorePointsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, timestamppb.New(earliest), resp.GetEarliestRecoveryTime())
	require.Equal(t, timestamppb.New(last), resp.GetLastSuccessfulBackupTime())
}

func TestServer_BackupErrors_MapToFailedPrecondition(t *testing.T) {
	for name, err := range map[string]error{
		"backup in progress": database.ErrBackupInProgress,
		"stopped":            database.ErrDatabaseStopped,
		"no recovery point":  database.ErrNoRecoveryPoint,
		"not configured":     database.ErrBackupNotConfigured,
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			s := database.NewServer(&fakeOps{err: err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, got := s.TriggerBackup(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.TriggerBackupRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(got))
		})
	}
}

func TestServer_GetUsage_ConvertsTheSample(t *testing.T) {
	// Arrange
	sampled, last := time.Unix(9000, 0).UTC(), time.Unix(5000, 0).UTC()
	ops := &fakeOps{usage: database.Usage{
		StorageProvisionedGB: 20,
		Sample:               &database.UsageSample{StorageUsedBytes: 123456, Connections: 9, SampleTime: sampled},
		LastSuccessfulBackup: &last,
	}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetUsage(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetUsageRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, int32(20), resp.GetStorageProvisionedGb())
	require.Equal(t, int64(123456), resp.GetStorageUsedBytes())
	require.Equal(t, int32(9), resp.GetConnections())
	require.Equal(t, timestamppb.New(sampled), resp.GetSampleTime())
	require.Equal(t, timestamppb.New(last), resp.GetLastSuccessfulBackupTime())
	require.Equal(t, dbID(1), ops.gotID)
}

func TestServer_GetUsage_LeavesTheMeasurementAbsentWithoutASample(t *testing.T) {
	// Arrange
	ops := &fakeOps{usage: database.Usage{StorageProvisionedGB: 20}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetUsage(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetUsageRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Nil(t, resp.StorageUsedBytes)
	require.Nil(t, resp.Connections)
	require.Nil(t, resp.GetSampleTime())
}

func TestServer_GetUsage_UnavailableMetricsAreUnavailable(t *testing.T) {
	// Arrange
	s := database.NewServer(&fakeOps{err: database.ErrUsageUnavailable}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetUsage(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetUsageRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}
