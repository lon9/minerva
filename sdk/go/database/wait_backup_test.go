package database_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
)

func TestWaitBackup_PollsTheListUntilTheBackupSettles(t *testing.T) {
	// Arrange: the wanted Backup is on the second page.
	var calls atomic.Int32
	client := newTestClient(t, &mockServer{listBackups: func(r *databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
		if r.PageToken == "" {
			return &databasev1.ListBackupsResponse{Backups: []*databasev1.Backup{{BackupId: "other"}}, NextPageToken: "t"}, nil
		}
		phase := commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
		if calls.Add(1) > 1 {
			phase = commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE
		}
		return &databasev1.ListBackupsResponse{Backups: []*databasev1.Backup{{BackupId: "b1", Status: &commonv1.ResourceStatus{Phase: phase}}}}, nil
	}})

	// Act
	got, err := client.WaitBackup(context.Background(), "p", "e", "d", "b1", time.Millisecond)

	// Assert
	if err != nil || got.GetStatus().GetPhase() != commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE {
		t.Fatalf("status=%v err=%v", got.GetStatus(), err)
	}
}

func TestWaitBackup_FailsWhenTheBackupIsNotListed(t *testing.T) {
	// Arrange
	client := newTestClient(t, &mockServer{listBackups: func(*databasev1.ListBackupsRequest) (*databasev1.ListBackupsResponse, error) {
		return &databasev1.ListBackupsResponse{}, nil
	}})

	// Act
	_, err := client.WaitBackup(context.Background(), "p", "e", "d", "gone", time.Millisecond)

	// Assert
	if status.Code(err) != codes.NotFound {
		t.Fatalf("err=%v, want NotFound", err)
	}
}
