package database_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/authztest"
	"github.com/lon9/minerva/services/database"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type captureRecorder struct {
	mu     sync.Mutex
	events []auditlog.Event
}

func (c *captureRecorder) Record(_ context.Context, e auditlog.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, e)
}

func newAuditedServer(ops *fakeOps, authz *authztest.FakePermissionChecker) (*database.Server, *captureRecorder) {
	rec := &captureRecorder{}
	return database.NewServer(ops, authz, database.WithAuditRecorder(rec)), rec
}

func metadataOf(t *testing.T, e auditlog.Event) map[string]any {
	t.Helper()
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(e.Metadata), &meta))
	return meta
}

func TestServer_CreateDatabase_RecordsWhatWasCreated(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.CreateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.CreateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DisplayName: "orders-db",
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "database.databases.create", e.Action)
	require.Equal(t, "database", e.ResourceType)
	require.Equal(t, dbID(1), e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, "user-1", e.ActorID)
	require.Equal(t, auditlog.ActorUser, e.ActorType)
	require.Equal(t, auditlog.OutcomeSuccess, e.Outcome)
	meta := metadataOf(t, e)
	require.Equal(t, testEnvID, meta["environment_id"])
	require.Equal(t, "orders-db", meta["display_name"])
	require.Equal(t, "db.small", meta["plan"])
	require.Equal(t, "17", meta["version"])
	require.Equal(t, "20", meta["storage_gb"])
	require.Equal(t, "true", meta["high_availability"])
	require.Equal(t, "true", meta["deletion_protection"])
}

func TestServer_UpdateDatabase_RecordsWhichFieldsWereChanged(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.UpdateDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.UpdateDatabaseRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
		Resource:   &databasev1.Database{DeletionProtection: false},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deletion_protection", "storage_gb"}},
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, "database.databases.update", rec.events[0].Action)
	require.Equal(t, dbID(1), rec.events[0].ResourceID)
	meta := metadataOf(t, rec.events[0])
	require.Equal(t, "deletion_protection,storage_gb", meta["changed_fields"], "turning protection off is the change worth finding later")
	require.Equal(t, "true", meta["deletion_protection"], "the stored state after the update")
}

func TestServer_DeleteStopAndStart_RecordOneEventEach(t *testing.T) {
	// Arrange
	ops := &fakeOps{db: sampleDatabase()}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())
	ctx := context.Background()

	// Act
	_, err := s.DeleteDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.DeleteDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})))
	require.NoError(t, err)
	_, err = s.StopDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.StopDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})))
	require.NoError(t, err)
	_, err = s.StartDatabase(connecttest.WithRequest(t, ctx, withCaller(&databasev1.StartDatabaseRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})))
	require.NoError(t, err)

	// Assert
	require.Len(t, rec.events, 3)
	require.Equal(t, "database.databases.delete", rec.events[0].Action)
	require.Equal(t, "database.databases.stop", rec.events[1].Action)
	require.Equal(t, "database.databases.start", rec.events[2].Action)
	for _, e := range rec.events {
		require.Equal(t, dbID(1), e.ResourceID)
		require.Equal(t, testEnvID, metadataOf(t, e)["environment_id"])
	}
}

func TestServer_RecordsNothingForAFailedOrDeniedOperation(t *testing.T) {
	// Arrange
	failing := &fakeOps{err: database.ErrDeletionProtected}
	s, rec := newAuditedServer(failing, authztest.NewAllowAllPermissionChecker())
	denied, deniedRec := newAuditedServer(&fakeOps{db: sampleDatabase()}, authztest.NewDenyAllPermissionChecker())

	// Act
	_, failErr := s.DeleteDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.DeleteDatabaseRequest{ProjectId: testProject})))
	_, denyErr := denied.DeleteDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.DeleteDatabaseRequest{ProjectId: testProject})))

	// Assert
	require.Error(t, failErr)
	require.Error(t, denyErr)
	require.Empty(t, rec.events)
	require.Empty(t, deniedRec.events)
}

func TestServer_AnAuditRecorderIsOptional(t *testing.T) {
	// Arrange: without WithAuditRecorder the Server must not need one.
	s := database.NewServer(&fakeOps{db: sampleDatabase()}, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.StopDatabase(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.StopDatabaseRequest{ProjectId: testProject})))

	// Assert
	require.NoError(t, err)
}

func TestServer_ReadDatabaseCredentials_IsAuditedOnEveryCallWithoutTheSecret(t *testing.T) {
	// Arrange
	ops := &fakeOps{creds: database.Credentials{User: "app", Password: "s3cret-value", URI: "postgresql://app:s3cret-value@h:5432/app"}}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())
	req := func() *databasev1.ReadDatabaseCredentialsRequest {
		return withCaller(&databasev1.ReadDatabaseCredentialsRequest{ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1)})
	}

	// Act
	_, err1 := s.ReadDatabaseCredentials(connecttest.WithRequest(t, context.Background(), req()))
	_, err2 := s.ReadDatabaseCredentials(connecttest.WithRequest(t, context.Background(), req()))

	// Assert
	require.NoError(t, err1)
	require.NoError(t, err2)
	require.Len(t, rec.events, 2, "each read is its own audit event")
	e := rec.events[0]
	require.Equal(t, "database.credentials.read", e.Action)
	require.Equal(t, dbID(1), e.ResourceID)
	require.Equal(t, testProject, e.ProjectID)
	require.Equal(t, testEnvID, metadataOf(t, e)["environment_id"])
	require.NotContains(t, e.Metadata, "s3cret-value")
}

func TestServer_RotateDatabaseCredentials_IsAudited(t *testing.T) {
	// Arrange
	ops := &fakeOps{}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.RotateDatabaseCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.RotateDatabaseCredentialsRequest{
		ProjectId: testProject, EnvironmentId: testEnvID, DatabaseId: dbID(1),
	})))

	// Assert
	require.NoError(t, err)
	require.Len(t, rec.events, 1)
	require.Equal(t, "database.credentials.rotate", rec.events[0].Action)
	require.Equal(t, dbID(1), rec.events[0].ResourceID)
}

func TestServer_CredentialsReads_AreNotAuditedWhenTheServiceRefuses(t *testing.T) {
	// Arrange
	ops := &fakeOps{err: database.ErrDatabaseNotFound}
	s, rec := newAuditedServer(ops, authztest.NewAllowAllPermissionChecker())

	// Act
	_, err := s.ReadDatabaseCredentials(connecttest.WithRequest(t, context.Background(), withCaller(&databasev1.ReadDatabaseCredentialsRequest{ProjectId: testProject})))

	// Assert
	require.Error(t, err)
	require.Empty(t, rec.events)
}
