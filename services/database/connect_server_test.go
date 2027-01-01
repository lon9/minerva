package database_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/services/database"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

// fakeOps records the calls the Connect handler forwards.
type fakeOps struct {
	db  *paasv1beta1.Database
	dbs []paasv1beta1.Database
	// next is the page token the fake returns.
	next string
	err  error

	info     database.ConnectionInfo
	creds    database.Credentials
	referers []string
	backups  []database.Backup
	backup   database.Backup
	points   database.RestorePoints
	usage    database.Usage

	calls       int
	gotCreate   database.CreateInput
	gotUpdate   database.UpdateInput
	gotProject  string
	gotEnv      string
	gotID       string
	gotPageSize int
	gotToken    string
	gotName     string
}

func (f *fakeOps) CreateDatabase(_ context.Context, in database.CreateInput) (*paasv1beta1.Database, error) {
	f.calls++
	f.gotCreate = in
	return f.db, f.err
}

func (f *fakeOps) GetDatabase(_ context.Context, projectID, envID, id string) (*paasv1beta1.Database, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.db, f.err
}

func (f *fakeOps) GetLimits(_ context.Context, projectID string) ([]database.ResourceLimit, error) {
	f.calls++
	f.gotProject = projectID
	return []database.ResourceLimit{{Resource: "databases", Limit: 10, Used: 1}}, f.err
}

func (f *fakeOps) ListDatabases(_ context.Context, projectID, envID, name string, pageSize int, token string) ([]paasv1beta1.Database, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotName, f.gotPageSize, f.gotToken = projectID, envID, name, pageSize, token
	return f.dbs, f.next, f.err
}

func (f *fakeOps) UpdateDatabase(_ context.Context, in database.UpdateInput) (*paasv1beta1.Database, error) {
	f.calls++
	f.gotUpdate = in
	return f.db, f.err
}

func (f *fakeOps) DeleteDatabase(_ context.Context, projectID, envID, id string) error {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.err
}

func (f *fakeOps) StopDatabase(_ context.Context, projectID, envID, id string) (*paasv1beta1.Database, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.db, f.err
}

func (f *fakeOps) StartDatabase(_ context.Context, projectID, envID, id string) (*paasv1beta1.Database, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.db, f.err
}

func (f *fakeOps) GetConnectionInfo(_ context.Context, projectID, envID, id string) (database.ConnectionInfo, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.info, f.err
}

func (f *fakeOps) ReadDatabaseCredentials(_ context.Context, projectID, envID, id string) (database.Credentials, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.creds, f.err
}

func (f *fakeOps) RotateDatabaseCredentials(_ context.Context, projectID, envID, id string) error {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.err
}

func (f *fakeOps) ReferencingConfigRevisions(_ context.Context, projectID, envID, id string) ([]string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.referers, f.err
}

func (f *fakeOps) ListBackups(_ context.Context, projectID, envID, id string, pageSize int, token string) ([]database.Backup, string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID, f.gotPageSize, f.gotToken = projectID, envID, id, pageSize, token
	return f.backups, f.next, f.err
}

func (f *fakeOps) TriggerBackup(_ context.Context, projectID, envID, id string) (database.Backup, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.backup, f.err
}

func (f *fakeOps) ListRestorePoints(_ context.Context, projectID, envID, id string) (database.RestorePoints, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.points, f.err
}

func (f *fakeOps) GetUsage(_ context.Context, projectID, envID, id string) (database.Usage, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotID = projectID, envID, id
	return f.usage, f.err
}

func withCaller[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func sampleDatabase() *paasv1beta1.Database {
	return existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		d.CreationTimestamp = metav1.NewTime(time.Unix(7000, 0).UTC())
		d.Spec.HighAvailability = true
		d.Status = paasv1beta1.DatabaseStatus{
			Phase:          paasv1beta1.DatabasePhaseUpdating,
			Endpoint:       &paasv1beta1.DatabaseEndpoint{Host: "db-0000000001-rw.env-env-uuid-1.svc", Port: 5432},
			ReadyInstances: 2,
			Conditions: []metav1.Condition{{
				Type: paasv1beta1.ConditionDatabaseReady, Status: metav1.ConditionFalse, Reason: "Resizing", Message: "growing volumes",
			}},
			LastSuccessfulBackup: &metav1.Time{Time: time.Unix(7100, 0).UTC()},
		}
	})
}

// TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService is the
// first test on purpose: Project Service and IAM Admin once shipped RPCs with no check at all.
func TestServer_EveryRPCChecksItsPermissionOnTheRequestedProjectBeforeTouchingTheService(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		call func(*database.Server) error
	}{
		{"CreateDatabase", "database.databases.create", func(s *database.Server) error {
			_, err := s.CreateDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.CreateDatabaseRequest{ProjectId: testProject})))
			return err
		}},
		{"GetDatabase", "database.databases.read", func(s *database.Server) error {
			_, err := s.GetDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.GetDatabaseRequest{ProjectId: testProject})))
			return err
		}},
		{"ListDatabases", "database.databases.read", func(s *database.Server) error {
			_, err := s.ListDatabases(connecttest.WithRequest(t, ctx, withCaller(&databasev1.ListDatabasesRequest{ProjectId: testProject})))
			return err
		}},
		{"GetLimits", "database.databases.read", func(s *database.Server) error {
			_, err := s.GetLimits(connecttest.WithRequest(t, ctx, withCaller(&databasev1.GetLimitsRequest{ProjectId: testProject})))
			return err
		}},
		{"UpdateDatabase", "database.databases.update", func(s *database.Server) error {
			_, err := s.UpdateDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.UpdateDatabaseRequest{
				ProjectId: testProject, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"display_name"}},
			})))
			return err
		}},
		{"DeleteDatabase", "database.databases.delete", func(s *database.Server) error {
			_, err := s.DeleteDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.DeleteDatabaseRequest{ProjectId: testProject})))
			return err
		}},
		{"StopDatabase", "database.databases.stop", func(s *database.Server) error {
			_, err := s.StopDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.StopDatabaseRequest{ProjectId: testProject})))
			return err
		}},
		{"StartDatabase", "database.databases.start", func(s *database.Server) error {
			_, err := s.StartDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.StartDatabaseRequest{ProjectId: testProject})))
			return err
		}},
		{"GetConnectionInfo", "database.databases.read", func(s *database.Server) error {
			_, err := s.GetConnectionInfo(connecttest.WithRequest(t, ctx, withCaller(&databasev1.GetConnectionInfoRequest{ProjectId: testProject})))
			return err
		}},
		{"ReadDatabaseCredentials", "database.credentials.read", func(s *database.Server) error {
			_, err := s.ReadDatabaseCredentials(connecttest.WithRequest(t, ctx, withCaller(&databasev1.ReadDatabaseCredentialsRequest{ProjectId: testProject})))
			return err
		}},
		{"RotateDatabaseCredentials", "database.credentials.rotate", func(s *database.Server) error {
			_, err := s.RotateDatabaseCredentials(connecttest.WithRequest(t, ctx, withCaller(&databasev1.RotateDatabaseCredentialsRequest{ProjectId: testProject})))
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
			require.Zero(t, ops.calls, "the service must not run for a caller without the permission")
			require.Equal(t, tc.key, authz.GotPermissionKey)
			require.Equal(t, testProject, authz.GotProjectID, "authorisation is on the request's project_id")
		})
		t.Run(tc.name+" is denied when the permission check itself fails", func(t *testing.T) {
			// Arrange: fail closed when IAM Authz is unreachable.
			ops := &fakeOps{db: sampleDatabase()}
			authz := &authztest.FakePermissionChecker{Err: errors.New("iam down")}

			// Act
			err := tc.call(database.NewServer(ops, authz))

			// Assert
			require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
			require.Zero(t, ops.calls)
		})
	}
}

func TestServer_RequestsWithoutACallerAreUnauthenticated(t *testing.T) {
	// Arrange: no ForwardAuth headers.
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.GetDatabase(connecttest.WithRequest(t, context.Background(), &databasev1.GetDatabaseRequest{ProjectId: testProject}))

	// Assert
	require.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_CreateDatabase_ForwardsTheRequestAndReturnsTheDatabase(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "orders-db", DisplayName: "Orders", Version: "17",
		Plan: databasev1.DatabasePlan_DATABASE_PLAN_SMALL, StorageGb: 20, HighAvailability: true,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, database.CreateInput{
		ProjectID: testProject, EnvironmentID: testEnvID, Name: "orders-db", DisplayName: "Orders", Version: "17",
		Plan: paasv1beta1.DatabasePlanSmall, StorageGB: 20, HighAvailability: true,
	}, ops.gotCreate)
	require.Equal(t, dbID(1), resp.GetDatabaseId())
}

func TestServer_CreateDatabase_DeletionProtectionIsOnlySetWhenSent(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	create := func(protection *bool) *bool {
		_, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
			ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "x", DeletionProtection: protection,
		})))
		require.NoError(t, err)
		return ops.gotCreate.DeletionProtection
	}

	// Act / Assert
	require.Nil(t, create(nil), "omitted means the service default (protected)")
	require.Equal(t, new(false), create(new(false)), "false has to be asked for explicitly")
}

func TestServer_CreateDatabase_RejectsAnUnknownPlanEnum(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "x", Plan: databasev1.DatabasePlan(99),
	})))

	// Assert
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	require.Zero(t, ops.calls)
}

func TestServer_GetDatabase_ConvertsSpecAndStatus(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, dbID(1)}, [3]string{ops.gotProject, ops.gotEnv, ops.gotID})
	got := resp
	require.Equal(t, dbID(1), got.GetDatabaseId())
	require.Equal(t, testProject, got.GetProjectId())
	require.Equal(t, testEnvID, got.GetEnvironmentId())
	require.Equal(t, "orders-db", got.GetDisplayName())
	require.Equal(t, databasev1.DatabaseEngine_DATABASE_ENGINE_POSTGRES, got.GetEngine())
	require.Equal(t, "17", got.GetVersion())
	require.Equal(t, databasev1.DatabasePlan_DATABASE_PLAN_SMALL, got.GetPlan())
	require.EqualValues(t, 20, got.GetStorageGb())
	require.True(t, got.GetHighAvailability())
	require.True(t, got.GetDeletionProtection())
	require.Equal(t, timestamppb.New(time.Unix(7000, 0)), got.GetCreateTime())
	st := got.GetStatus()
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, st.GetPhase())
	require.Equal(t, "Resizing", st.GetReason())
	require.Equal(t, "growing volumes", st.GetMessage())
	require.Equal(t, "db-0000000001-rw.env-env-uuid-1.svc", st.GetEndpoint().GetHost())
	require.EqualValues(t, 5432, st.GetEndpoint().GetPort())
	require.EqualValues(t, 2, st.GetReadyInstances())
	require.Equal(t, timestamppb.New(time.Unix(7100, 0)), st.GetLastSuccessfulBackupTime())
	require.Nil(t, st.GetEarliestRecoveryTime())
}

func TestServer_GetDatabase_WithNoStatusYetReportsProvisioningInProgress(t *testing.T) {
	// Arrange: the Orchestrator has not reconciled the new Database.
	fresh := existingDatabase(1, "orders-db")
	s := database.NewServer(&fakeOps{db: fresh}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetDatabaseRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resp.GetStatus().GetPhase())
	require.Nil(t, resp.GetStatus().GetEndpoint())
}

func TestServer_GetDatabase_ReportsADatabaseBeingDeletedAsDeleting(t *testing.T) {
	// Arrange: the finalizer holds the object, and the Orchestrator may not have written the phase yet.
	deleting := existingDatabase(1, "orders-db", func(d *paasv1beta1.Database) {
		now := metav1.Now()
		d.DeletionTimestamp = &now
		d.Finalizers = []string{paasv1beta1.DatabaseFinalizer}
		d.Status.Phase = paasv1beta1.DatabasePhaseReady
	})
	s := database.NewServer(&fakeOps{db: deleting}, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetDatabaseRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, resp.GetStatus().GetPhase())
}

func TestServer_ListDatabases_ForwardsPagingAndConvertsEachItem(t *testing.T) {
	// Arrange
	ops := &fakeOps{dbs: []paasv1beta1.Database{*sampleDatabase(), *existingDatabase(2, "billing-db")}, next: "tok-2"}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ListDatabases(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ListDatabasesRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, PageSize: 2, PageToken: "tok-1",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, 2, ops.gotPageSize)
	require.Equal(t, "tok-1", ops.gotToken)
	require.Equal(t, "tok-2", resp.GetNextPageToken())
	require.Len(t, resp.GetDatabases(), 2)
	require.Equal(t, dbID(2), resp.GetDatabases()[1].GetDatabaseId())
}

func TestServer_UpdateDatabase_ForwardsTheResourceAndTheMaskToTheService(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	resource := &databasev1.Database{Plan: databasev1.DatabasePlan_DATABASE_PLAN_MEDIUM, StorageGb: 50, Etag: "7"}
	mask := &fieldmaskpb.FieldMask{Paths: []string{"plan", "storage_gb"}}

	// Act
	_, err := s.UpdateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.UpdateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1), Resource: resource, UpdateMask: mask,
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, testProject, ops.gotUpdate.ProjectID)
	require.Equal(t, dbID(1), ops.gotUpdate.DatabaseID)
	require.True(t, proto.Equal(resource, ops.gotUpdate.Resource))
	require.True(t, proto.Equal(mask, ops.gotUpdate.UpdateMask))
}

func TestServer_ListDatabases_ForwardsTheNameFilter(t *testing.T) {
	// Arrange
	ops := &fakeOps{}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.ListDatabases(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ListDatabasesRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, Name: "orders-db",
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "orders-db", ops.gotName)
}

func TestServer_DeleteStopAndStart_ForwardTheIdentifiers(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	// Act / Assert
	_, err := s.DeleteDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.DeleteDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})))
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, dbID(1)}, [3]string{ops.gotProject, ops.gotEnv, ops.gotID})

	ops.gotID = ""
	_, err = s.StopDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.StopDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})))
	require.NoError(t, err)
	require.Equal(t, dbID(1), ops.gotID)

	ops.gotID = ""
	_, err = s.StartDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.StartDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})))
	require.NoError(t, err)
	require.Equal(t, dbID(1), ops.gotID)
}

func TestServer_MapsServiceErrorsToConnectCodes(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code connect.Code
	}{
		{"not found", database.ErrDatabaseNotFound, connect.CodeNotFound},
		{"unknown environment", envensure.ErrEnvironmentNotFound, connect.CodeNotFound},
		{"invalid argument", database.ErrInvalidArgument, connect.CodeInvalidArgument},
		{"duplicate name", database.ErrDuplicateName, connect.CodeAlreadyExists},
		{"cluster quota", database.ErrQuotaExceeded, connect.CodeResourceExhausted},
		{"project not active", database.ErrProjectNotActive, connect.CodeFailedPrecondition},
		{"project limit", database.ErrLimitExceeded, connect.CodeResourceExhausted},
		{"deletion protected", database.ErrDeletionProtected, connect.CodeFailedPrecondition},
		{"already deleting", database.ErrDatabaseDeleting, connect.CodeFailedPrecondition},
		{"storage not expandable", database.ErrStorageNotExpandable, connect.CodeFailedPrecondition},
		{"backup required", database.ErrBackupRequired, connect.CodeFailedPrecondition},
		{"namespace not ready", &envensure.NamespaceNotReadyError{Reason: "Creating"}, connect.CodeUnavailable},
		{"conflict", database.ErrConflict, connect.CodeAborted},
		{"stale etag", etag.ErrMismatch, connect.CodeAborted},
		{"missing etag", etag.ErrRequired, connect.CodeInvalidArgument},
		{"immutable field", fieldmask.ErrImmutable, connect.CodeFailedPrecondition},
		{"anything else", errors.New("etcd exploded: secret detail"), connect.CodeInternal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			s := database.NewServer(&fakeOps{err: tc.err}, authztest.NewAllowAllPermissionChecker())

			// Act
			_, err := s.GetDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetDatabaseRequest{ProjectId: testProject})))

			// Assert
			require.Equal(t, tc.code, connect.CodeOf(err))
			if tc.code == connect.CodeInternal {
				require.NotContains(t, err.Error(), "secret detail", "an unexpected error's text stays in the server log")
			}
		})
	}
}

func TestServer_GetConnectionInfo_ReturnsHowToReachTheDatabaseWithoutAPassword(t *testing.T) {
	// Arrange
	ops := &fakeOps{info: database.ConnectionInfo{
		Host: testHost, Port: 5432, DBName: "app", User: "app", CACert: "PEM", URI: "postgresql://app@h:5432/app",
	}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.GetConnectionInfo(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.GetConnectionInfoRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, [3]string{testProject, testEnvID, dbID(1)}, [3]string{ops.gotProject, ops.gotEnv, ops.gotID})
	require.Equal(t, testHost, resp.GetHost())
	require.Equal(t, int32(5432), resp.GetPort())
	require.Equal(t, "PEM", resp.GetCaCert())
	require.Equal(t, "postgresql://app@h:5432/app", resp.GetUri())
}

func TestServer_ReadDatabaseCredentials_ReturnsThePassword(t *testing.T) {
	// Arrange
	ops := &fakeOps{creds: database.Credentials{User: "app", Password: "s3cret", URI: "postgresql://app:s3cret@h:5432/app"}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	resp, err := s.ReadDatabaseCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ReadDatabaseCredentialsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "s3cret", resp.GetPassword())
	require.Equal(t, "postgresql://app:s3cret@h:5432/app", resp.GetUri())
}

func TestServer_RotateAndDelete_ReportTheConfigRevisionsThatReferenceTheDatabase(t *testing.T) {
	// Arrange
	ops := &fakeOps{referers: []string{"app-settings-2"}}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	// Act
	rotated, rotateErr := s.RotateDatabaseCredentials(connecttest.WithRequest(t, ctx, withCaller(&databasev1.RotateDatabaseCredentialsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))
	deleted, deleteErr := s.DeleteDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.DeleteDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, rotateErr)
	require.NoError(t, deleteErr)
	require.Equal(t, []string{"app-settings-2"}, rotated.GetReferencingConfigRevisions())
	require.Equal(t, []string{"app-settings-2"}, deleted.GetReferencingConfigRevisions())
}

func TestServer_CredentialsRPCs_MapUnavailableToFailedPrecondition(t *testing.T) {
	// Arrange
	ops := &fakeOps{err: database.ErrCredentialsUnavailable}
	s := database.NewServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.ReadDatabaseCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ReadDatabaseCredentialsRequest{ProjectId: testProject})))

	// Assert
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
}
