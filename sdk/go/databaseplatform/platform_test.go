package databaseplatform_test

import (
	"context"
	"testing"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type mockServer struct {
	databasev1.UnimplementedDatabasePlatformAdminServiceServer
	list      func(*databasev1.ListDatabasesAcrossProjectsRequest) (*databasev1.ListDatabasesAcrossProjectsResponse, error)
	forceStop func(*databasev1.ForceStopDatabaseRequest) (*databasev1.ForceStopDatabaseResponse, error)
}

func (m *mockServer) ListDatabasesAcrossProjects(_ context.Context, r *databasev1.ListDatabasesAcrossProjectsRequest) (*databasev1.ListDatabasesAcrossProjectsResponse, error) {
	return m.list(r)
}

func (m *mockServer) ForceStopDatabase(_ context.Context, r *databasev1.ForceStopDatabaseRequest) (*databasev1.ForceStopDatabaseResponse, error) {
	return m.forceStop(r)
}

func TestListDatabasesAcrossProjects_PassesProjectFilterAndFollowsPageTokens(t *testing.T) {
	// Arrange
	var seen []*databasev1.ListDatabasesAcrossProjectsRequest
	client := newTestClient(t, &mockServer{
		list: func(r *databasev1.ListDatabasesAcrossProjectsRequest) (*databasev1.ListDatabasesAcrossProjectsResponse, error) {
			seen = append(seen, r)
			if r.GetPageToken() == "" {
				return &databasev1.ListDatabasesAcrossProjectsResponse{Databases: []*databasev1.DatabaseSummary{{DatabaseId: "db1"}}, NextPageToken: "p2"}, nil
			}
			return &databasev1.ListDatabasesAcrossProjectsResponse{Databases: []*databasev1.DatabaseSummary{{DatabaseId: "db2"}}}, nil
		},
	})

	// Act
	var ids []string
	for db, err := range client.ListDatabasesAcrossProjects(context.Background(), "proj-1") {
		if err != nil {
			t.Fatalf("ListDatabasesAcrossProjects: %v", err)
		}
		ids = append(ids, db.GetDatabaseId())
	}

	// Assert
	if len(ids) != 2 || ids[0] != "db1" || ids[1] != "db2" {
		t.Fatalf("ids = %v, want [db1 db2]", ids)
	}
	if seen[0].GetProjectId() != "proj-1" || seen[1].GetPageToken() != "p2" {
		t.Errorf("requests = %v, want the project filter on every page and the token on page 2", seen)
	}
}

func TestForceStopDatabase_SendsEveryIdentifierAndReason(t *testing.T) {
	// Arrange
	var seen *databasev1.ForceStopDatabaseRequest
	client := newTestClient(t, &mockServer{
		forceStop: func(r *databasev1.ForceStopDatabaseRequest) (*databasev1.ForceStopDatabaseResponse, error) {
			seen = r
			return &databasev1.ForceStopDatabaseResponse{}, nil
		},
	})

	// Act
	err := client.ForceStopDatabase(context.Background(), "proj-1", "env-1", "db-1", "abuse report 42")

	// Assert
	if err != nil {
		t.Fatalf("ForceStopDatabase: %v", err)
	}
	if seen.GetProjectId() != "proj-1" || seen.GetEnvironmentId() != "env-1" || seen.GetDatabaseId() != "db-1" || seen.GetReason() != "abuse report 42" {
		t.Errorf("request = %v, want every identifier and the reason passed through", seen)
	}
}
