package database

import (
	"context"
	"fmt"

	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/services/database/backupcreds"
)

const (
	// deletedDatabaseBackupGraceDays is how long a deleted Database's backups stay restorable
	// (ADR-0118: the same seven days as its tombstone).
	deletedDatabaseBackupGraceDays = 7
	// deletedProjectBackupGraceDays is the shortest period a lifecycle rule allows. Project
	// deletion has no grace period of its own (the Project already waited out ADR-0074's).
	deletedProjectBackupGraceDays = 1
)

// storageExpiry is the part of StoragePlatformAdminService the BackupCleaner calls.
type storageExpiry interface {
	ExpireSystemBucketPrefix(ctx context.Context, in *storagev1.ExpireSystemBucketPrefixRequest, opts ...grpc.CallOption) (*storagev1.ExpireSystemBucketPrefixResponse, error)
}

// BackupCleaner schedules the backups of deleted Databases for removal through Storage Service
// lifecycle rules. Once a Cluster is gone nothing runs Barman's retention policy, so its
// backups and WAL would stay forever (ADR-0118). Barman writes to <project_id>/<database_id>/
// in the backups bucket (services/orchestrator buildObjectStore).
type BackupCleaner struct {
	storage storageExpiry
}

// NewBackupCleaner wires a BackupCleaner. The caller must be the service that owns the backups
// bucket (the Storage Service derives the bucket name from the caller's identity).
func NewBackupCleaner(s storageExpiry) *BackupCleaner {
	return &BackupCleaner{storage: s}
}

// ExpireDatabase schedules one deleted Database's backups for removal after the restore grace
// period. Idempotent. Call it only after the Database is actually being deleted.
func (b *BackupCleaner) ExpireDatabase(ctx context.Context, projectID, databaseID string) error {
	if projectID == "" || databaseID == "" {
		return invalidArgument("project_id and database_id must not be empty")
	}
	return b.expire(ctx, projectID+"/"+databaseID+"/", deletedDatabaseBackupGraceDays)
}

// ExpireProject schedules every backup of a deleted Project for removal. Idempotent.
func (b *BackupCleaner) ExpireProject(ctx context.Context, projectID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	return b.expire(ctx, projectID+"/", deletedProjectBackupGraceDays)
}

func (b *BackupCleaner) expire(ctx context.Context, prefix string, days int32) error {
	_, err := b.storage.ExpireSystemBucketPrefix(ctx, &storagev1.ExpireSystemBucketPrefixRequest{
		Purpose: backupcreds.BucketPurpose, Prefix: prefix, ExpireAfterDays: days,
	})
	if err != nil {
		return fmt.Errorf("database: expire backups under %q: %w", prefix, err)
	}
	return nil
}
