package database

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"

	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// WaitBackup polls ListBackups until the Backup is settled. There is no
// GetBackup, so a Backup missing from the list is a NotFound error.
func (c *Client) WaitBackup(ctx context.Context, projectID, environmentID, databaseID, backupID string, interval time.Duration) (*databasev1.Backup, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*databasev1.Backup, error) {
			for b, err := range c.ListBackups(ctx, projectID, environmentID, databaseID) {
				if err != nil {
					return nil, err
				}
				if b.GetBackupId() == backupID {
					return b, nil
				}
			}
			return nil, grpcstatus.Errorf(codes.NotFound, "database: backup %s is not listed", backupID)
		},
		func(b *databasev1.Backup) bool { return status.Settled(b.GetStatus()) })
}
