package database_test

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/database"
)

// mockServer records the last request of each RPC and answers with the canned reply.
type mockServer struct {
	databasev1.UnimplementedDatabaseServiceServer

	create      func(*databasev1.CreateDatabaseRequest) (*databasev1.Database, error)
	get         func(*databasev1.GetDatabaseRequest) (*databasev1.Database, error)
	list        func(*databasev1.ListDatabasesRequest) (*databasev1.ListDatabasesResponse, error)
	listBackups func(*databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error)

	got any
}

func (m *mockServer) CreateDatabase(_ context.Context, r *databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
	m.got = r
	return m.create(r)
}
func (m *mockServer) GetDatabase(_ context.Context, r *databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
	m.got = r
	if m.get != nil {
		return m.get(r)
	}
	return &databasev1.Database{DatabaseId: r.DatabaseId}, nil
}
func (m *mockServer) ListDatabases(_ context.Context, r *databasev1.ListDatabasesRequest) (*databasev1.ListDatabasesResponse, error) {
	return m.list(r)
}
func (m *mockServer) UpdateDatabase(_ context.Context, r *databasev1.UpdateDatabaseRequest) (*databasev1.Database, error) {
	m.got = r
	return r.Resource, nil
}
func (m *mockServer) DeleteDatabase(_ context.Context, r *databasev1.DeleteDatabaseRequest) (*databasev1.DeleteDatabaseResponse, error) {
	m.got = r
	return &databasev1.DeleteDatabaseResponse{ReferencingConfigRevisions: []string{"rev-1"}}, nil
}
func (m *mockServer) StopDatabase(_ context.Context, r *databasev1.StopDatabaseRequest) (*databasev1.Database, error) {
	m.got = r
	return &databasev1.Database{DatabaseId: r.DatabaseId, Suspended: true}, nil
}
func (m *mockServer) StartDatabase(_ context.Context, r *databasev1.StartDatabaseRequest) (*databasev1.Database, error) {
	m.got = r
	return &databasev1.Database{DatabaseId: r.DatabaseId}, nil
}
func (m *mockServer) GetConnectionInfo(_ context.Context, r *databasev1.GetConnectionInfoRequest) (*databasev1.ConnectionInfo, error) {
	m.got = r
	return &databasev1.ConnectionInfo{Host: "h", Port: 5432}, nil
}
func (m *mockServer) ReadDatabaseCredentials(_ context.Context, r *databasev1.ReadDatabaseCredentialsRequest) (*databasev1.DatabaseCredentials, error) {
	m.got = r
	return &databasev1.DatabaseCredentials{User: "app", Password: "pw"}, nil
}
func (m *mockServer) RotateDatabaseCredentials(_ context.Context, r *databasev1.RotateDatabaseCredentialsRequest) (*databasev1.RotateDatabaseCredentialsResponse, error) {
	m.got = r
	return &databasev1.RotateDatabaseCredentialsResponse{}, nil
}
func (m *mockServer) ListBackups(_ context.Context, r *databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
	return m.listBackups(r)
}
func (m *mockServer) TriggerBackup(_ context.Context, r *databasev1.TriggerBackupRequest) (*databasev1.Backup, error) {
	m.got = r
	return &databasev1.Backup{BackupId: "b-1", Manual: true}, nil
}
func (m *mockServer) ListRestorePoints(_ context.Context, r *databasev1.ListRestorePointsRequest) (*databasev1.RestorePoints, error) {
	m.got = r
	return &databasev1.RestorePoints{EarliestRecoveryTime: timestamppb.New(time.Unix(100, 0))}, nil
}

func (m *mockServer) GetUsage(_ context.Context, r *databasev1.GetUsageRequest) (*databasev1.DatabaseUsage, error) {
	m.got = r
	return &databasev1.DatabaseUsage{StorageProvisionedGb: 20}, nil
}

func TestCreateDatabase_SendsTheRequestAndReturnsTheDatabase(t *testing.T) {
	// Arrange
	m := &mockServer{create: func(r *databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
		return &databasev1.Database{DatabaseId: "db-1", DisplayName: r.DisplayName}, nil
	}}
	client := newTestClient(t, m)

	// Act
	db, err := client.CreateDatabase(context.Background(), &databasev1.CreateDatabaseRequest{ProjectId: "p", EnvironmentId: "e", DisplayName: "main"})

	// Assert
	if err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	got := m.got.(*databasev1.CreateDatabaseRequest)
	if db.DatabaseId != "db-1" || got.ProjectId != "p" || got.EnvironmentId != "e" {
		t.Errorf("db=%v req=%v", db, got)
	}
}

func TestCreateDatabase_RetriesWhileTheNamespaceIsNotReady(t *testing.T) {
	// Arrange
	calls := 0
	client := newTestClient(t, &mockServer{create: func(*databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
		calls++
		if calls < 3 {
			return nil, status.Error(codes.Unavailable, "namespace not ready")
		}
		return &databasev1.Database{DatabaseId: "db-1"}, nil
	}}, database.WithCreateRetry(5, time.Millisecond))

	// Act
	db, err := client.CreateDatabase(context.Background(), &databasev1.CreateDatabaseRequest{})

	// Assert
	if err != nil || db.DatabaseId != "db-1" || calls != 3 {
		t.Errorf("db=%v err=%v calls=%d", db, err, calls)
	}
}

func TestCreateDatabase_DoesNotRetryOtherErrors(t *testing.T) {
	// Arrange
	calls := 0
	client := newTestClient(t, &mockServer{create: func(*databasev1.CreateDatabaseRequest) (*databasev1.Database, error) {
		calls++
		return nil, status.Error(codes.AlreadyExists, "taken")
	}}, database.WithCreateRetry(5, time.Millisecond))

	// Act
	_, err := client.CreateDatabase(context.Background(), &databasev1.CreateDatabaseRequest{})

	// Assert
	if status.Code(err) != codes.AlreadyExists || calls != 1 {
		t.Errorf("err=%v calls=%d", err, calls)
	}
}

func TestListDatabases_FollowsEveryPage(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{list: func(r *databasev1.ListDatabasesRequest) (*databasev1.ListDatabasesResponse, error) {
		if r.PageToken == "" {
			return &databasev1.ListDatabasesResponse{Databases: []*databasev1.Database{{DatabaseId: "a"}}, NextPageToken: "t2"}, nil
		}
		return &databasev1.ListDatabasesResponse{Databases: []*databasev1.Database{{DatabaseId: "b"}}}, nil
	}})

	// Act
	var ids []string
	for db, err := range client.ListDatabases(context.Background(), "p", "e") {
		if err != nil {
			t.Fatalf("ListDatabases: %v", err)
		}
		ids = append(ids, db.DatabaseId)
	}

	// Assert
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Errorf("ids=%v", ids)
	}
}

func TestUpdateDatabase_PassesTheMaskThrough(t *testing.T) {
	// Arrange
	m := &mockServer{}
	client := newTestClient(t, m)

	// Act
	_, err := client.UpdateDatabase(context.Background(), &databasev1.UpdateDatabaseRequest{
		ProjectId: "p", EnvironmentId: "e", DatabaseId: "db",
		Resource:   &databasev1.Database{StorageGb: 20},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"storage_gb"}},
	})

	// Assert
	if err != nil {
		t.Fatalf("UpdateDatabase: %v", err)
	}
	got := m.got.(*databasev1.UpdateDatabaseRequest)
	if got.Resource.StorageGb != 20 || got.UpdateMask.Paths[0] != "storage_gb" {
		t.Errorf("req=%v", got)
	}
}

func TestIdentifiedCalls_CarryTheScopeAndDatabaseID(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		call func(*database.Client) error
		want func(any) (p, e, d string)
	}{
		{"Get", func(c *database.Client) error { _, err := c.GetDatabase(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.GetDatabaseRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"Delete", func(c *database.Client) error { _, err := c.DeleteDatabase(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.DeleteDatabaseRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"Stop", func(c *database.Client) error { _, err := c.StopDatabase(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.StopDatabaseRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"Start", func(c *database.Client) error { _, err := c.StartDatabase(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.StartDatabaseRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"ConnectionInfo", func(c *database.Client) error { _, err := c.GetConnectionInfo(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.GetConnectionInfoRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"ReadCredentials", func(c *database.Client) error { _, err := c.ReadDatabaseCredentials(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.ReadDatabaseCredentialsRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"RotateCredentials", func(c *database.Client) error { _, err := c.RotateDatabaseCredentials(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.RotateDatabaseCredentialsRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"TriggerBackup", func(c *database.Client) error { _, err := c.TriggerBackup(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.TriggerBackupRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"RestorePoints", func(c *database.Client) error { _, err := c.ListRestorePoints(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.ListRestorePointsRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
		{"GetUsage", func(c *database.Client) error { _, err := c.GetUsage(ctx, "p", "e", "d"); return err },
			func(a any) (string, string, string) {
				r := a.(*databasev1.GetUsageRequest)
				return r.ProjectId, r.EnvironmentId, r.DatabaseId
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			m := &mockServer{}
			client := newTestClient(t, m)

			// Act
			err := tt.call(client)

			// Assert
			if err != nil {
				t.Fatalf("call: %v", err)
			}
			if p, e, d := tt.want(m.got); p != "p" || e != "e" || d != "d" {
				t.Errorf("scope = %q/%q/%q", p, e, d)
			}
		})
	}
}

func TestListBackups_FollowsEveryPage(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{listBackups: func(r *databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
		if r.DatabaseId != "d" {
			t.Errorf("database_id = %q", r.DatabaseId)
		}
		if r.PageToken == "" {
			return &databasev1.ListBackupsResponse{Backups: []*databasev1.Backup{{BackupId: "b1"}}, NextPageToken: "t"}, nil
		}
		return &databasev1.ListBackupsResponse{Backups: []*databasev1.Backup{{BackupId: "b2"}}}, nil
	}})

	// Act
	var ids []string
	for b, err := range client.ListBackups(context.Background(), "p", "e", "d") {
		if err != nil {
			t.Fatalf("ListBackups: %v", err)
		}
		ids = append(ids, b.BackupId)
	}

	// Assert
	if len(ids) != 2 {
		t.Errorf("ids=%v", ids)
	}
}
