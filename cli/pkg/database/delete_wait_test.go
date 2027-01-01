package database_test

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	"github.com/lon9/minerva/cli/pkg/clitest"
	"github.com/lon9/minerva/cli/pkg/database"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

type goneServerDatabase struct {
	databasev1.UnimplementedDatabaseServiceServer
	deleting string
}

func (s *goneServerDatabase) DeleteDatabase(context.Context, *databasev1.DeleteDatabaseRequest) (*databasev1.DeleteDatabaseResponse, error) {
	return &databasev1.DeleteDatabaseResponse{}, nil
}

func (s *goneServerDatabase) GetDatabase(context.Context, *databasev1.GetDatabaseRequest) (*databasev1.Database, error) {
	if s.deleting != "" {
		return &databasev1.Database{Status: &databasev1.DatabaseStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: s.deleting}}, nil
	}
	return nil, grpcstatus.Error(codes.NotFound, "gone")
}

func TestDatabaseDelete_Wait(t *testing.T) {
	for _, tc := range []struct {
		deleting string
		wantErr  bool
	}{{"", false}, {"DeletionBlocked", true}} {
		// Arrange
		server := &goneServerDatabase{deleting: tc.deleting}
		f, stdout := clitest.NewFactory(t, func(s *grpc.Server) { databasev1.RegisterDatabaseServiceServer(s, server) })

		// Act
		err := clitest.Exec(t, clitest.NewRootCmd(database.NewCommand(f)), stdout, "databases", "delete", "33333333-3333-3333-3333-333333333333", "--yes", "--project", "11111111-1111-1111-1111-111111111111", "--environment", "22222222-2222-2222-2222-222222222222", "--wait")

		// Assert
		if (err != nil) != tc.wantErr {
			t.Errorf("deleting=%q: err = %v\noutput:\n%s", tc.deleting, err, stdout.String())
		}
		if tc.wantErr && err != nil && !strings.Contains(err.Error(), "DeletionBlocked") {
			t.Errorf("unexpected error: %v", err)
		}
	}
}
