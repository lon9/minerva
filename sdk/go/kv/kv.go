package kv

import (
	"context"
	"iter"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateKVStore creates a KVStore in the Environment named by req. It retries while the server
// answers UNAVAILABLE (the Environment's Namespace is not there yet) up to the configured
// attempts, then returns the last error. Provisioning continues after it returns: follow it with
// GetKVStore or WaitKVStore.
func (c *Client) CreateKVStore(ctx context.Context, req *kvv1.CreateKVStoreRequest) (*kvv1.KVStore, error) {
	var lastErr error
	for attempt := 1; attempt <= c.createAttempts; attempt++ {
		kv, err := c.svc.CreateKVStore(ctx, req)
		if status.Code(err) != codes.Unavailable {
			return kv, err
		}
		lastErr = err
		if attempt == c.createAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(c.createBackoff):
		}
	}
	return nil, lastErr
}

// GetKVStore returns the KVStore identified by kvID.
func (c *Client) GetKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVStore, error) {
	return c.svc.GetKVStore(ctx, &kvv1.GetKVStoreRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}

// ListKVStores lazily iterates every KVStore in the Environment.
func (c *Client) ListKVStores(ctx context.Context, projectID, environmentID string) iter.Seq2[*kvv1.KVStore, error] {
	return paging.All(func(pageToken string) ([]*kvv1.KVStore, string, error) {
		resp, err := c.svc.ListKVStores(ctx, &kvv1.ListKVStoresRequest{ProjectId: projectID, EnvironmentId: environmentID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.KvStores, resp.NextPageToken, nil
	})
}

// UpdateKVStore changes only the fields named in req.UpdateMask, taken from req.Resource. A plan
// change recreates the Pod, which drops the contents.
func (c *Client) UpdateKVStore(ctx context.Context, req *kvv1.UpdateKVStoreRequest) (*kvv1.KVStore, error) {
	return c.svc.UpdateKVStore(ctx, req)
}

// DeleteKVStore permanently deletes the KVStore. The response names the ConfigRevisions whose
// kv_refs pointed at it.
func (c *Client) DeleteKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.DeleteKVStoreResponse, error) {
	return c.svc.DeleteKVStore(ctx, &kvv1.DeleteKVStoreRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}

// StopKVStore stops the KVStore. Nothing is persisted, so its contents are lost.
func (c *Client) StopKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVStore, error) {
	return c.svc.StopKVStore(ctx, &kvv1.StopKVStoreRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}

// StartKVStore resumes a stopped KVStore, empty.
func (c *Client) StartKVStore(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVStore, error) {
	return c.svc.StartKVStore(ctx, &kvv1.StartKVStoreRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}

// GetConnectionInfo returns how to reach the KVStore, without the password.
func (c *Client) GetConnectionInfo(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.ConnectionInfo, error) {
	return c.svc.GetConnectionInfo(ctx, &kvv1.GetConnectionInfoRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}

// ReadKVCredentials returns the app user's password in plaintext. Every call is audited server-side.
func (c *Client) ReadKVCredentials(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.KVCredentials, error) {
	return c.svc.ReadKVCredentials(ctx, &kvv1.ReadKVCredentialsRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}

// RotateKVCredentials replaces the password and restarts the KVStore, which drops its contents.
// The response names the ConfigRevisions that reference it.
func (c *Client) RotateKVCredentials(ctx context.Context, projectID, environmentID, kvID string) (*kvv1.RotateKVCredentialsResponse, error) {
	return c.svc.RotateKVCredentials(ctx, &kvv1.RotateKVCredentialsRequest{ProjectId: projectID, EnvironmentId: environmentID, KvStoreId: kvID})
}
