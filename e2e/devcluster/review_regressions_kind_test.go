package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
	resourcestatus "github.com/lon9/minerva/sdk/go/status"
)

// Regression tests for two Kind-stack defects that the envtest e2e cannot see because they
// live in ServiceAccount RBAC and NetworkPolicy (review items PXV-02, PXV-03; TST-13).

const (
	// The log read is capped at 8 s inside build-admin; anything near the old 93 s hang fails.
	buildLogsReadBudget = 30 * time.Second
	configDatabaseWait  = 2 * time.Minute
	logArchiveWait      = 30 * time.Second
)

// TestConfigOnKindStack_DatabaseRefIsAcceptedForADatabaseInTheEnvironment fails with INTERNAL when
// the config-admin ClusterRole cannot read Databases (PXV-02): the Config Service verifies the
// reference by reading the Database CRD under its own ServiceAccount.
func TestConfigOnKindStack_DatabaseRefIsAcceptedForADatabaseInTheEnvironment(t *testing.T) {
	// Arrange
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	projectID := s.newProject(ctx, t)
	for _, name := range []string{"database", "config"} {
		_, err := s.api.Project.EnableService(ctx, projectID, name)
		require.NoError(t, err)
	}
	environment, err := s.api.Project.CreateEnvironment(connecttest.WithRequest(t, ctx, &projectv1.CreateEnvironmentRequest{ProjectId: projectID, Name: "dev"}))
	require.NoError(t, err)

	var db *databasev1.Database
	require.Eventually(t, func() bool {
		var err error
		db, err = s.api.Database.CreateDatabase(connecttest.WithRequest(t, ctx, &databasev1.CreateDatabaseRequest{
			ProjectId: projectID, EnvironmentId: environment.EnvironmentId, Name: "e2e", DisplayName: "e2e",
			Plan: databasev1.DatabasePlan_DATABASE_PLAN_NANO, StorageGb: 1,
		}))
		if code := status.Code(err); code == codes.FailedPrecondition || code == codes.Unavailable {
			return false // the service gate or the Environment's Namespace is not ready yet
		}
		require.NoError(t, err)
		return true
	}, configDatabaseWait, pubsubPoll, "the Database was never created")
	// Registered after newProject, so it runs before the Project is deleted.
	t.Cleanup(func() { s.deleteProtectedDatabase(t, projectID, environment.EnvironmentId, db.DatabaseId) })

	// Act
	var revision *configv1.ConfigRevision
	require.Eventually(t, func() bool {
		var err error
		revision, err = s.api.Config.CreateConfigRevision(connecttest.WithRequest(t, ctx, &configv1.CreateConfigRevisionRequest{
			ProjectId: projectID, EnvironmentId: environment.EnvironmentId, ConfigName: "app",
			DatabaseRefs: []*configv1.DatabaseRef{{Name: "DATABASE_URL", DatabaseId: db.DatabaseId, Key: "uri"}},
		}))
		// FailedPrecondition: the service gate lags behind EnableService for a few seconds (PXV-14).
		if code := status.Code(err); code == codes.Unavailable || code == codes.FailedPrecondition {
			return false
		}
		require.NoError(t, err, "a Database in the same Environment must be accepted, not answered with INTERNAL")
		return true
	}, configDatabaseWait, pubsubPoll)

	// Assert
	require.Len(t, revision.DatabaseRefs, 1)
	require.Equal(t, db.DatabaseId, revision.DatabaseRefs[0].DatabaseId)
}

// deleteProtectedDatabase clears the default deletion protection and asks for the deletion. It
// does not wait for the instances to go (the stack's Orchestrator removes them, which can take
// minutes). The update is retried because the Orchestrator's writes move the etag.
func (s *pubsubStack) deleteProtectedDatabase(t *testing.T, projectID, environmentID, databaseID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), configDatabaseWait)
	defer cancel()
	require.Eventually(t, func() bool {
		current, err := s.api.Database.GetDatabase(ctx, projectID, environmentID, databaseID)
		if err == nil {
			_, err = s.api.Database.UpdateDatabase(ctx, &databasev1.UpdateDatabaseRequest{
				ProjectId: projectID, EnvironmentId: environmentID, DatabaseId: databaseID,
				Resource:   &databasev1.Database{DeletionProtection: false, Etag: current.GetEtag()},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"deletion_protection"}},
			})
		}
		if err == nil {
			_, err = s.api.Database.DeleteDatabase(ctx, projectID, environmentID, databaseID)
		}
		if err != nil {
			t.Logf("retrying the Database deletion: %v", err)
		}
		return err == nil
	}, configDatabaseWait, pubsubPoll, "database %s could not be deleted", databaseID)
}

// TestBuildOnKindStack_LogsOfAFinishedBuildAreReadable fails (after a long hang) when build-admin
// cannot reach the log bucket through the SeaweedFS NetworkPolicy (PXV-03).
func TestBuildOnKindStack_LogsOfAFinishedBuildAreReadable(t *testing.T) {
	// Arrange: a Function deploy runs a real Build; its logs are read once the Build has ended
	// (the Function itself need not become Ready).
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()
	s := connectPubsubStack(ctx, t)
	d := startHelloFunctionDeploy(ctx, t, s)

	var finished *buildv1.Build
	require.Eventually(t, func() bool {
		for b, err := range s.api.Build.ListBuilds(ctx, d.projectID, d.environment.EnvironmentId, "") {
			require.NoError(t, err)
			if resourcestatus.Settled(b.GetStatus()) {
				finished = b
				return true
			}
		}
		return false
	}, functionBuildWait, functionPoll, "the Function deploy never produced a finished Build")

	// Act: the log is archived a few seconds after the phase turns Succeeded/Failed, so
	// "not available yet" (FailedPrecondition) is retried; every single read must still return fast.
	var (
		logs     []byte
		err      error
		slowRead time.Duration
	)
	require.Eventually(t, func() bool {
		readCtx, cancelRead := context.WithTimeout(ctx, buildLogsReadBudget)
		defer cancelRead()
		started := time.Now()
		logs, err = s.api.Build.GetBuildLogs(readCtx, d.projectID, d.environment.EnvironmentId, finished.BuildId)
		if elapsed := time.Since(started); elapsed > slowRead {
			slowRead = elapsed
		}
		return status.Code(err) != codes.FailedPrecondition
	}, logArchiveWait, time.Second, "the Build log was never archived")

	// Assert
	require.NoError(t, err, "reading a finished Build's logs failed")
	require.NotEmpty(t, logs)
	require.Less(t, slowRead, buildLogsReadBudget, "a log read hung instead of failing fast")
}
