package kv

import (
	"context"
	"time"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/sdk/go/internal/poll"
	"github.com/lon9/minerva/sdk/go/status"
)

// ResourceStatus returns the KVStore's status as the common ResourceStatus, so the one
// terminal-state rule in sdk/go/status (ADR-0136) applies to it.
func ResourceStatus(k *kvv1.KVStore) *commonv1.ResourceStatus {
	s := k.GetStatus()
	if s == nil {
		return nil
	}
	return &commonv1.ResourceStatus{Phase: s.GetPhase(), Reason: s.GetReason(), Message: s.GetMessage()}
}

// WaitKVStore polls the KVStore every interval (a default when not positive) until it is settled
// (AVAILABLE, FAILED, STOPPED or DELETED) and returns it. A FAILED KVStore is returned without an
// error; the caller decides what that means. It stops with ctx's error if ctx ends first.
func (c *Client) WaitKVStore(ctx context.Context, projectID, environmentID, kvID string, interval time.Duration) (*kvv1.KVStore, error) {
	return poll.Until(ctx, interval,
		func(ctx context.Context) (*kvv1.KVStore, error) {
			return c.GetKVStore(ctx, projectID, environmentID, kvID)
		},
		func(k *kvv1.KVStore) bool { return status.Settled(ResourceStatus(k)) })
}
