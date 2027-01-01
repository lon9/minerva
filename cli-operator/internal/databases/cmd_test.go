package databases_test

import (
	"context"
	"strings"
	"testing"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type fakeAdmin struct {
	databasev1.UnimplementedDatabasePlatformAdminServiceServer

	listSeen []*databasev1.ListDatabasesAcrossProjectsRequest
	stopSeen []*databasev1.ForceStopDatabaseRequest
}

func (f *fakeAdmin) ListDatabasesAcrossProjects(_ context.Context, r *databasev1.ListDatabasesAcrossProjectsRequest) (*databasev1.ListDatabasesAcrossProjectsResponse, error) {
	f.listSeen = append(f.listSeen, r)
	return &databasev1.ListDatabasesAcrossProjectsResponse{Databases: []*databasev1.DatabaseSummary{
		{DatabaseId: "db-1", ProjectId: "proj-a", EnvironmentId: "env-a", ClusterId: "west", DisplayName: "orders", Version: "16", Plan: databasev1.DatabasePlan_DATABASE_PLAN_SMALL, StorageGb: 10, Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE},
	}}, nil
}

func (f *fakeAdmin) ForceStopDatabase(_ context.Context, r *databasev1.ForceStopDatabaseRequest) (*databasev1.ForceStopDatabaseResponse, error) {
	f.stopSeen = append(f.stopSeen, r)
	return &databasev1.ForceStopDatabaseResponse{}, nil
}

func TestList_PrintsEachDatabaseWithItsProjectAndCluster(t *testing.T) {
	// Arrange
	f, stdout := newTestFactory(t, &fakeAdmin{})

	// Act
	err := execCommand(t, f, stdout, "databases", "list")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v\noutput:\n%s", err, stdout.String())
	}
	for _, want := range []string{"DATABASE_ID", "PROJECT_ID", "CLUSTER", "db-1", "proj-a", "west", "orders"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("output missing %q:\n%s", want, stdout.String())
		}
	}
}

func TestList_ProjectFlagNarrowsTheServerQuery(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "databases", "list", "--project", "proj-a")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(admin.listSeen) == 0 || admin.listSeen[0].GetProjectId() != "proj-a" {
		t.Errorf("server requests = %v, want project_id proj-a", admin.listSeen)
	}
}

func TestForceStop_SendsEveryIdentifierAndTheReason(t *testing.T) {
	// Arrange
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "databases", "force-stop", "--project", "proj-a", "--environment", "env-a", "--database", "db-1", "--reason", "abuse report 42", "--yes")

	// Assert
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(admin.stopSeen) != 1 {
		t.Fatalf("ForceStopDatabase calls = %d, want 1", len(admin.stopSeen))
	}
	got := admin.stopSeen[0]
	if got.GetProjectId() != "proj-a" || got.GetEnvironmentId() != "env-a" || got.GetDatabaseId() != "db-1" || got.GetReason() != "abuse report 42" {
		t.Errorf("request = %v, want every identifier and the reason", got)
	}
}

func TestForceStop_RejectsBlankReasonBeforeCallingTheServer(t *testing.T) {
	// Arrange: the reason is audited on the tenant side, so a blank one must never reach the server.
	admin := &fakeAdmin{}
	f, stdout := newTestFactory(t, admin)

	// Act
	err := execCommand(t, f, stdout, "databases", "force-stop", "--project", "proj-a", "--environment", "env-a", "--database", "db-1", "--reason", "   ", "--yes")

	// Assert
	if err == nil || !strings.Contains(err.Error(), "reason") {
		t.Fatalf("err = %v, want a reason error", err)
	}
	if len(admin.stopSeen) != 0 {
		t.Errorf("ForceStopDatabase was called %d times, want 0", len(admin.stopSeen))
	}
}
