package database

import (
	"context"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
)

// WaitDatabaseDeleted waits until the Database is gone, and fails when its deletion is blocked.
func (c *Client) WaitDatabaseDeleted(ctx context.Context, projectID, environmentID, databaseID string, interval time.Duration) error {
	return poll.Gone(ctx, interval, func(ctx context.Context) (*commonv1.ResourceStatus, error) {
		r, err := c.GetDatabase(ctx, projectID, environmentID, databaseID)
		return ResourceStatus(r), err
	})
}
