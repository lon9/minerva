package storageplatform

import (
	"context"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

// EnsureSystemBucket creates the caller's internal bucket for purpose if it
// does not exist and returns its physical name (sys-<service>-<purpose>).
// Idempotent. Versioning cannot be turned off once enabled (ADR-0065).
func (c *Client) EnsureSystemBucket(ctx context.Context, purpose string, versioningEnabled bool) (string, error) {
	resp, err := c.admin.EnsureSystemBucket(ctx, &storagev1.EnsureSystemBucketRequest{
		Purpose: purpose, VersioningEnabled: versioningEnabled,
	})
	if err != nil {
		return "", err
	}
	return resp.GetBucketName(), nil
}

// GetSystemBucketCredentials returns short-lived credentials scoped to the
// caller's own bucket for purpose, limited to accesses. The response contains
// a secret access key: handle it as a secret.
func (c *Client) GetSystemBucketCredentials(ctx context.Context, purpose string, accesses ...storagev1.DataAccess) (*storagev1.GetStorageCredentialsResponse, error) {
	return c.admin.GetSystemBucketCredentials(ctx, &storagev1.GetSystemBucketCredentialsRequest{
		Purpose: purpose, Accesses: accesses,
	})
}

// ExpireSystemBucketPrefix adds a lifecycle rule that deletes objects under
// prefix (which must end in "/") after expireAfterDays days. Idempotent.
func (c *Client) ExpireSystemBucketPrefix(ctx context.Context, purpose, prefix string, expireAfterDays int32) error {
	_, err := c.admin.ExpireSystemBucketPrefix(ctx, &storagev1.ExpireSystemBucketPrefixRequest{
		Purpose: purpose, Prefix: prefix, ExpireAfterDays: expireAfterDays,
	})
	return err
}

// GetBucketReadCredentials returns short-lived read-only credentials for one
// tenant bucket, named by its logical name (ADR-0137). Only the
// platform-automation service group may call it. The response contains a secret
// access key: handle it as a secret.
func (c *Client) GetBucketReadCredentials(ctx context.Context, projectID, bucketName string) (*storagev1.GetStorageCredentialsResponse, error) {
	return c.admin.GetBucketReadCredentials(ctx, &storagev1.GetBucketReadCredentialsRequest{
		ProjectId: projectID, BucketName: bucketName,
	})
}
