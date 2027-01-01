package database

import (
	"context"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	databasev1 "github.com/lon9/minerva/proto/paas/database/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// ResourceStatus returns the Database's status as the common ResourceStatus,
// so the one terminal-state rule in sdk/go/status (ADR-0136) applies to it.
func ResourceStatus(d *databasev1.Database) *commonv1.ResourceStatus {
	s := d.GetStatus()
	if s == nil {
		return nil
	}
	return &commonv1.ResourceStatus{Phase: s.GetPhase(), Reason: s.GetReason(), Message: s.GetMessage()}
}

// WaitDatabase polls the Database every interval (a default when not positive)
// until it is settled (AVAILABLE, FAILED, STOPPED or DELETED) and returns it.
// A FAILED Database is returned without an error; the caller decides what that
// means. It stops with ctx's error if ctx ends first.
func (c *Client) WaitDatabase(ctx context.Context, projectID, environmentID, databaseID string, interval time.Duration) (*databasev1.Database, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*databasev1.Database, error) {
			return c.GetDatabase(ctx, projectID, environmentID, databaseID)
		},
		func(d *databasev1.Database) bool { return status.Settled(ResourceStatus(d)) })
}
