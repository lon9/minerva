// Package seaweedfs is the SeaweedFS-facing BucketBackend used by
// storage-controller. It talks to SeaweedFS's S3 API (ADR-0061, ADR-0065):
// bucket creation, versioning and the full-version purge all have standard S3
// operations, so no SeaweedFS-specific admin API is needed.
package seaweedfs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/lon9/minerva/pkg/s3util"
	"github.com/lon9/minerva/services/storage"
)

// region is a placeholder: SeaweedFS ignores it but the SigV4 signer needs one.
const region = "us-east-1"

// deleteBatchSize is the S3 DeleteObjects limit.
const deleteBatchSize = 1000

// Config locates the SeaweedFS S3 gateway and the credentials storage-controller
// uses to manage buckets.
type Config struct {
	Endpoint  string
	AccessKey string
	SecretKey string
}

func (c Config) validate() error {
	switch {
	case c.Endpoint == "":
		return errors.New("seaweedfs: endpoint must not be empty")
	case c.AccessKey == "":
		return errors.New("seaweedfs: access key must not be empty")
	case c.SecretKey == "":
		return errors.New("seaweedfs: secret key must not be empty")
	}
	return nil
}

const (
	// lifecycleSettle is how long a written rule is given to be overwritten by a writer that
	// had read before it, and lifecycleWrites how often it is written.
	lifecycleSettle = 500 * time.Millisecond
	lifecycleWrites = 5
)

// S3Backend implements storage.BucketBackend over the S3 API.
type S3Backend struct {
	client *s3.Client
	// lifecycleMu serializes ExpirePrefix's read-modify-write of a bucket's rules within this
	// process. Across replicas the caller holds the bucket (storage.BucketLocker).
	lifecycleMu sync.Mutex
	now         func() time.Time
}

// NewS3Backend builds an S3Backend for the given gateway.
func NewS3Backend(cfg Config) (*S3Backend, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	client := s3.New(s3.Options{
		BaseEndpoint: aws.String(cfg.Endpoint),
		Region:       region,
		UsePathStyle: true,
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
	})
	return &S3Backend{client: client, now: time.Now}, nil
}

// EnsureBucket creates the bucket; an existing one is a success.
func (b *S3Backend) EnsureBucket(ctx context.Context, physicalName string) error {
	_, err := b.client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(physicalName)})
	if err != nil && !hasErrorCode(err, "BucketAlreadyOwnedByYou", "BucketAlreadyExists") {
		return fmt.Errorf("seaweedfs: create bucket %q: %w", physicalName, err)
	}
	return b.blockPublicAccess(ctx, physicalName)
}

// blockPublicAccess keeps every object of the bucket unreadable without a credential. The session
// policy already refuses public ACLs, but SeaweedFS does not apply it to the ACL of a multipart
// upload, which would then publish the finished object.
func (b *S3Backend) blockPublicAccess(ctx context.Context, physicalName string) error {
	_, err := b.client.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{
		Bucket: aws.String(physicalName),
		PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
			BlockPublicAcls:       aws.Bool(true),
			IgnorePublicAcls:      aws.Bool(true),
			BlockPublicPolicy:     aws.Bool(true),
			RestrictPublicBuckets: aws.Bool(true),
		},
	})
	if err != nil {
		return fmt.Errorf("seaweedfs: block public access to %q: %w", physicalName, err)
	}
	return nil
}

// Ping lists the buckets, the cheapest call that needs the S3 gateway and the filer behind it.
func (b *S3Backend) Ping(ctx context.Context) error {
	if _, err := b.client.ListBuckets(ctx, &s3.ListBucketsInput{}); err != nil {
		return fmt.Errorf("seaweedfs: list buckets: %w", err)
	}
	return nil
}

// EnableVersioning turns versioning on. There is deliberately no counterpart
// that turns it off (ADR-0065 Decision 2).
func (b *S3Backend) EnableVersioning(ctx context.Context, physicalName string) error {
	_, err := b.client.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
		Bucket: aws.String(physicalName),
		VersioningConfiguration: &s3types.VersioningConfiguration{
			Status: s3types.BucketVersioningStatusEnabled,
		},
	})
	if err != nil {
		return fmt.Errorf("seaweedfs: enable versioning on %q: %w", physicalName, err)
	}
	return nil
}

// ExpirePrefix adds a lifecycle rule that expires everything under prefix after days, keeping
// the bucket's other rules (see mergeExpiryRule). It is idempotent, and a bucket that does
// not exist is a success, as in DeleteBucket.
//
// The configuration can only be replaced as a whole, so another writer can drop the rule.
// Replicas are serialized by storage.SystemBucketService. The rule is still read back after a
// moment and written again if it is gone, for a writer outside that lock.
func (b *S3Backend) ExpirePrefix(ctx context.Context, physicalName, prefix string, days int32) error {
	b.lifecycleMu.Lock()
	defer b.lifecycleMu.Unlock()
	for attempt := 0; ; attempt++ {
		var current []s3types.LifecycleRule
		got, err := b.client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: aws.String(physicalName)})
		switch {
		case err == nil:
			current = got.Rules
		case hasErrorCode(err, "NoSuchBucket"):
			// Nothing was ever stored, so there is nothing to expire.
			return nil
		case !hasErrorCode(err, "NoSuchLifecycleConfiguration"):
			return fmt.Errorf("seaweedfs: read lifecycle of %q: %w", physicalName, err)
		}
		if hasExpiryRule(current, prefix, b.now()) {
			return nil
		}
		if attempt == lifecycleWrites {
			return fmt.Errorf("seaweedfs: lifecycle rule of %q for %q keeps being overwritten", physicalName, prefix)
		}
		_, err = b.client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
			Bucket:                 aws.String(physicalName),
			LifecycleConfiguration: &s3types.BucketLifecycleConfiguration{Rules: mergeExpiryRule(current, prefix, days, b.now())},
		})
		if err != nil {
			return fmt.Errorf("seaweedfs: write lifecycle of %q: %w", physicalName, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("seaweedfs: confirm lifecycle of %q: %w", physicalName, ctx.Err())
		case <-time.After(lifecycleSettle):
		}
	}
}

// DeleteBucket removes every object version and delete marker, then the bucket
// itself. A bucket that is already gone is a success.
func (b *S3Backend) DeleteBucket(ctx context.Context, physicalName string) error {
	if err := b.purgeVersions(ctx, physicalName); err != nil {
		if hasErrorCode(err, "NoSuchBucket") {
			return nil
		}
		return fmt.Errorf("seaweedfs: purge bucket %q: %w", physicalName, err)
	}
	_, err := b.client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(physicalName)})
	if err != nil && !hasErrorCode(err, "NoSuchBucket") {
		return fmt.Errorf("seaweedfs: delete bucket %q: %w", physicalName, err)
	}
	return nil
}

// BucketUsage sums the object versions and their bytes in the bucket. Every
// version counts because noncurrent versions occupy storage; delete markers hold
// no data and are not counted. It implements storage.BucketUsageSource.
func (b *S3Backend) BucketUsage(ctx context.Context, physicalName string) (storage.BucketUsage, error) {
	var usage storage.BucketUsage
	input := &s3.ListObjectVersionsInput{Bucket: aws.String(physicalName)}
	for {
		page, err := b.client.ListObjectVersions(ctx, input)
		if hasErrorCode(err, "NoSuchBucket") {
			return storage.BucketUsage{}, storage.ErrPhysicalBucketNotFound
		}
		if err != nil {
			return storage.BucketUsage{}, fmt.Errorf("seaweedfs: list versions of %q: %w", physicalName, err)
		}
		for _, v := range page.Versions {
			usage.Objects++
			usage.Bytes += aws.ToInt64(v.Size)
		}
		if !aws.ToBool(page.IsTruncated) {
			return usage, nil
		}
		input.KeyMarker = page.NextKeyMarker
		input.VersionIdMarker = page.NextVersionIdMarker
	}
}

// purgeVersions deletes every version and delete marker page by page. Listing
// is restarted from the top after each page because deletion invalidates the
// continuation markers.
func (b *S3Backend) purgeVersions(ctx context.Context, bucket string) error {
	for {
		page, err := b.client.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{
			Bucket:  aws.String(bucket),
			MaxKeys: aws.Int32(deleteBatchSize),
		})
		if err != nil {
			return err
		}
		ids := make([]s3types.ObjectIdentifier, 0, len(page.Versions)+len(page.DeleteMarkers))
		for _, v := range page.Versions {
			ids = append(ids, s3types.ObjectIdentifier{Key: v.Key, VersionId: v.VersionId})
		}
		for _, m := range page.DeleteMarkers {
			ids = append(ids, s3types.ObjectIdentifier{Key: m.Key, VersionId: m.VersionId})
		}
		if len(ids) == 0 {
			return nil
		}
		out, err := b.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: aws.String(bucket),
			Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(true)},
		})
		if err != nil {
			return err
		}
		if len(out.Errors) > 0 {
			first := out.Errors[0]
			return fmt.Errorf("delete %d objects failed, first: %s: %s", len(out.Errors), aws.ToString(first.Code), aws.ToString(first.Message))
		}
	}
}

func hasErrorCode(err error, codes ...string) bool { return s3util.HasErrorCode(err, codes...) }
