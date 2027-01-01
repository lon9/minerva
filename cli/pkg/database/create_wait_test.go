package database_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/database"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type waitBackupServer struct {
	databasev1.UnimplementedDatabaseServiceServer
	status *commonv1.ResourceStatus
}

func (s *waitBackupServer) TriggerBackup(context.Context, *databasev1.TriggerBackupRequest) (*databasev1.Backup, error) {
	return &databasev1.Backup{BackupId: "b1", Status: s.status}, nil
}

func (s *waitBackupServer) ListBackups(context.Context, *databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
	return &databasev1.ListBackupsResponse{Backups: []*databasev1.Backup{{BackupId: "b1", Status: s.status}}}, nil
}

func TestBackupsCreate_Wait(t *testing.T) {
	for _, tc := range []struct {
		phase   commonv1.ResourcePhase
		reason  string
		wantErr bool
	}{
		{commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "", false},
		{commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Broken", true},
	} {
		// Arrange
		status := &commonv1.ResourceStatus{Phase: tc.phase, Reason: tc.reason}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { databasev1.RegisterDatabaseServiceServer(s, &waitBackupServer{status: status}) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(database.NewCommand(f)), stdout, "databases", "backups", "create", "33333333-3333-3333-3333-333333333333", "--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("%v %q: err = %v\noutput:\n%s", tc.phase, tc.reason, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "did not become ready") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
