package secret

import (
	"context"
	"iter"
	"time"

	"google.golang.org/protobuf/proto"

	secretv1 "github.com/lon9/minerva/proto/paas/secret/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateSecret creates an empty secret; add its value with AddSecretVersion.
func (c *Client) CreateSecret(ctx context.Context, req *secretv1.CreateSecretRequest) (*secretv1.Secret, error) {
	return c.svc.CreateSecret(ctx, req)
}

// GetSecret returns a secret's metadata, never a value.
func (c *Client) GetSecret(ctx context.Context, projectID, secretID string) (*secretv1.Secret, error) {
	return c.svc.GetSecret(ctx, &secretv1.GetSecretRequest{ProjectId: projectID, SecretId: secretID})
}

// ListSecrets lazily iterates the secrets matching req, whose PageToken is
// managed here.
func (c *Client) ListSecrets(ctx context.Context, req *secretv1.ListSecretsRequest) iter.Seq2[*secretv1.Secret, error] {
	return paging.All(func(pageToken string) ([]*secretv1.Secret, string, error) {
		page := proto.CloneOf(req)
		page.PageToken = pageToken
		resp, err := c.svc.ListSecrets(ctx, page)
		if err != nil {
			return nil, "", err
		}
		return resp.Secrets, resp.NextPageToken, nil
	})
}

// UpdateSecret changes only the fields named in req.UpdateMask.
func (c *Client) UpdateSecret(ctx context.Context, req *secretv1.UpdateSecretRequest) (*secretv1.Secret, error) {
	return c.svc.UpdateSecret(ctx, req)
}

// DeleteSecret soft-deletes a secret; it can be restored until its purge_time.
func (c *Client) DeleteSecret(ctx context.Context, projectID, secretID string) (*secretv1.Secret, error) {
	resp, err := c.svc.DeleteSecret(ctx, &secretv1.DeleteSecretRequest{ProjectId: projectID, SecretId: secretID})
	if err != nil {
		return nil, err
	}
	return resp.GetSecret(), nil
}

// RestoreSecret brings a deleted secret back.
func (c *Client) RestoreSecret(ctx context.Context, projectID, secretID string) (*secretv1.Secret, error) {
	return c.svc.RestoreSecret(ctx, &secretv1.RestoreSecretRequest{ProjectId: projectID, SecretId: secretID})
}

// AddSecretVersion stores a new value. It is not idempotent, so it is never
// retried here: after an ambiguous failure, check ListSecretVersions.
func (c *Client) AddSecretVersion(ctx context.Context, projectID, secretID string, data []byte) (*secretv1.SecretVersion, error) {
	return c.svc.AddSecretVersion(ctx, &secretv1.AddSecretVersionRequest{ProjectId: projectID, SecretId: secretID, Data: data})
}

// ListSecretVersions lazily iterates a secret's versions, newest first.
func (c *Client) ListSecretVersions(ctx context.Context, projectID, secretID string) iter.Seq2[*secretv1.SecretVersion, error] {
	return paging.All(func(pageToken string) ([]*secretv1.SecretVersion, string, error) {
		resp, err := c.svc.ListSecretVersions(ctx, &secretv1.ListSecretVersionsRequest{ProjectId: projectID, SecretId: secretID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Versions, resp.NextPageToken, nil
	})
}

// EnableSecretVersion enables a disabled version.
func (c *Client) EnableSecretVersion(ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error) {
	return c.svc.EnableSecretVersion(ctx, &secretv1.EnableSecretVersionRequest{ProjectId: projectID, SecretId: secretID, Version: version})
}

// DisableSecretVersion stops a version from being read.
func (c *Client) DisableSecretVersion(ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error) {
	return c.svc.DisableSecretVersion(ctx, &secretv1.DisableSecretVersionRequest{ProjectId: projectID, SecretId: secretID, Version: version})
}

// DestroySecretVersion erases a version's value permanently.
func (c *Client) DestroySecretVersion(ctx context.Context, projectID, secretID string, version int32) (*secretv1.SecretVersion, error) {
	return c.svc.DestroySecretVersion(ctx, &secretv1.DestroySecretVersionRequest{ProjectId: projectID, SecretId: secretID, Version: version})
}

// AccessSecretVersion returns the value of the secret called name; version 0 is
// the highest enabled one. The result may come from the cache (see the package
// documentation). It is the caller's own copy.
func (c *Client) AccessSecretVersion(ctx context.Context, projectID, name string, version int32) (*secretv1.AccessSecretVersionResponse, error) {
	key := cacheKey{projectID: projectID, name: name, version: version}
	// The lifetime counts from the start of the fetch, never from its end.
	start := c.now()
	if c.ttl > 0 {
		c.mu.Lock()
		entry, ok := c.cache[key]
		if ok && !start.Before(entry.expires) {
			delete(c.cache, key)
			ok = false
		}
		c.mu.Unlock()
		if ok {
			return proto.CloneOf(entry.response), nil
		}
	}
	resp, err := c.svc.AccessSecretVersion(ctx, &secretv1.AccessSecretVersionRequest{ProjectId: projectID, SecretName: name, Version: version})
	if err != nil {
		return nil, err
	}
	if c.ttl > 0 {
		c.store(key, proto.CloneOf(resp), start.Add(c.ttl))
	}
	return resp, nil
}

// maxCacheEntries bounds the values one Client keeps in memory.
const maxCacheEntries = 1000

// store caches a value, first dropping the expired ones and, when the cache is
// full, the one that expires soonest.
func (c *Client) store(key cacheKey, response *secretv1.AccessSecretVersionResponse, expires time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	soonest, _, ok := c.dropExpired()
	if _, replacing := c.cache[key]; ok && !replacing && len(c.cache) >= maxCacheEntries {
		delete(c.cache, soonest)
	}
	c.cache[key] = cacheEntry{response: response, expires: expires}
	c.arm()
}

// dropExpired removes the expired values and returns the one expiring next; ok is
// false when none is left. c.mu is held.
func (c *Client) dropExpired() (soonest cacheKey, expires time.Time, ok bool) {
	now := c.now()
	for k, e := range c.cache {
		if !now.Before(e.expires) {
			delete(c.cache, k)
		} else if !ok || e.expires.Before(expires) {
			soonest, expires, ok = k, e.expires, true
		}
	}
	return soonest, expires, ok
}

// arm sets the one timer that drops the next value when it expires, so that no value
// stays in memory past its lifetime. c.mu is held.
func (c *Client) arm() {
	if c.sweeper != nil {
		c.sweeper.Stop()
		c.sweeper = nil
	}
	if _, expires, ok := c.dropExpired(); ok {
		c.sweeper = time.AfterFunc(expires.Sub(c.now()), func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.arm()
		})
	}
}
