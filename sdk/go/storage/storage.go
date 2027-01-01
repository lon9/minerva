package storage

import (
	"context"
	"iter"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
	"github.com/lon9/minerva/sdk/go/internal/paging"
)

// CreateBucket creates a Bucket in the Project named by req.
func (c *Client) CreateBucket(ctx context.Context, req *storagev1.CreateBucketRequest) (*storagev1.Bucket, error) {
	return c.svc.CreateBucket(ctx, req)
}

// GetBucket returns the Bucket named name in the Project.
func (c *Client) GetBucket(ctx context.Context, projectID, name string) (*storagev1.Bucket, error) {
	return c.svc.GetBucket(ctx, &storagev1.GetBucketRequest{ProjectId: projectID, BucketName: name})
}

// ListBuckets lazily iterates every Bucket in the Project.
func (c *Client) ListBuckets(ctx context.Context, projectID string) iter.Seq2[*storagev1.Bucket, error] {
	return paging.All(func(pageToken string) ([]*storagev1.Bucket, string, error) {
		resp, err := c.svc.ListBuckets(ctx, &storagev1.ListBucketsRequest{ProjectId: projectID, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Buckets, resp.NextPageToken, nil
	})
}

// UpdateBucket changes the labels of the Bucket named by req.Name; labels is the
// only updatable path and replaces the whole label set.
func (c *Client) UpdateBucket(ctx context.Context, req *storagev1.UpdateBucketRequest) (*storagev1.Bucket, error) {
	return c.svc.UpdateBucket(ctx, req)
}

// DeleteBucket requests soft deletion of the Bucket; it is purged after the
// grace period unless RestoreBucket cancels it first.
func (c *Client) DeleteBucket(ctx context.Context, projectID, name string) (*storagev1.Bucket, error) {
	resp, err := c.svc.DeleteBucket(ctx, &storagev1.DeleteBucketRequest{ProjectId: projectID, BucketName: name})
	if err != nil {
		return nil, err
	}
	return resp.GetBucket(), nil
}

// RestoreBucket cancels a pending deletion of the Bucket.
func (c *Client) RestoreBucket(ctx context.Context, projectID, name string) (*storagev1.Bucket, error) {
	return c.svc.RestoreBucket(ctx, &storagev1.RestoreBucketRequest{ProjectId: projectID, BucketName: name})
}

// GetStorageCredentials issues temporary S3 credentials limited to the named
// Bucket and the requested accesses. The secret in the response is never
// logged by the SDK; callers own its handling.
func (c *Client) GetStorageCredentials(ctx context.Context, projectID, bucketName string, accesses ...storagev1.DataAccess) (*storagev1.GetStorageCredentialsResponse, error) {
	return c.svc.GetStorageCredentials(ctx, &storagev1.GetStorageCredentialsRequest{ProjectId: projectID, BucketName: bucketName, Accesses: accesses})
}

// PutObject writes a small object (at most 256 KiB); use GetStorageCredentials
// and an S3 client for anything larger.
func (c *Client) PutObject(ctx context.Context, req *storagev1.PutObjectRequest) (*storagev1.ObjectInfo, error) {
	resp, err := c.svc.PutObject(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Object, nil
}

// GetObject reads a small object; its content is Text when it is valid UTF-8
// and Data otherwise.
func (c *Client) GetObject(ctx context.Context, projectID, bucketName, key string) (*storagev1.GetObjectResponse, error) {
	return c.svc.GetObject(ctx, &storagev1.GetObjectRequest{ProjectId: projectID, BucketName: bucketName, Key: key})
}

// ListObjects lazily iterates the Bucket's objects whose key starts with prefix.
func (c *Client) ListObjects(ctx context.Context, projectID, bucketName, prefix string) iter.Seq2[*storagev1.ObjectInfo, error] {
	return paging.All(func(pageToken string) ([]*storagev1.ObjectInfo, string, error) {
		resp, err := c.svc.ListObjects(ctx, &storagev1.ListObjectsRequest{ProjectId: projectID, BucketName: bucketName, Prefix: prefix, PageToken: pageToken})
		if err != nil {
			return nil, "", err
		}
		return resp.Objects, resp.NextPageToken, nil
	})
}

// GetLimits returns the Project's Bucket count limit and how many Buckets it has.
func (c *Client) GetLimits(ctx context.Context, projectID string) ([]*commonv1.ResourceLimit, error) {
	resp, err := c.svc.GetLimits(ctx, &storagev1.GetLimitsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	return resp.Limits, nil
}
