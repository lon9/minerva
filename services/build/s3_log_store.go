package build

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/s3util"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

const (
	// LogsBucketPurpose is the purpose build passes to StoragePlatformAdminService;
	// Storage derives the bucket sys-<service>-logs from it and the caller's
	// verified service name (ADR-0092).
	LogsBucketPurpose = "logs"

	// s3Region is a placeholder: the S3-compatible store ignores it but the
	// SigV4 signer needs one.
	s3Region = "us-east-1"

	// maxLogReadBytes bounds what Get loads into memory. The archiver already
	// caps each container at 4MiB, so this only guards against a foreign object.
	maxLogReadBytes = 32 << 20
)

// systemBucketClient is the subset of storagev1.StoragePlatformAdminServiceClient
// S3LogStore needs.
type systemBucketClient interface {
	EnsureSystemBucket(ctx context.Context, in *storagev1.EnsureSystemBucketRequest, opts ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error)
	GetSystemBucketCredentials(ctx context.Context, in *storagev1.GetSystemBucketCredentialsRequest, opts ...grpc.CallOption) (*storagev1.GetStorageCredentialsResponse, error)
}

// S3LogStore keeps Build logs in the build service's system bucket. It asks
// Storage for short-lived credentials scoped to one operation per call: archives
// are rare (one per Build), so caching them would only add state. The bucket is
// created lazily on first use so Storage being down never stops build-controller
// from starting (ADR-0092 Decision 9).
type S3LogStore struct {
	storage   systemBucketClient
	endpoint  string
	s3Options []func(*s3.Options)

	mu      sync.Mutex
	ensured bool
}

func NewS3LogStore(storage systemBucketClient, endpoint string, opts ...S3LogStoreOption) *S3LogStore {
	store := &S3LogStore{storage: storage, endpoint: endpoint}
	for _, opt := range opts {
		opt(store)
	}
	return store
}

// S3LogStoreOption adjusts NewS3LogStore.
type S3LogStoreOption func(*S3LogStore)

// WithS3HTTPClient sends the S3 requests with client, e.g. one that trusts the private CA of the
// Platform's workload entryPoint.
func WithS3HTTPClient(client *http.Client) S3LogStoreOption {
	return func(s *S3LogStore) {
		s.s3Options = append(s.s3Options, func(o *s3.Options) { o.HTTPClient = client })
	}
}

// Put stores data under key and returns "s3://<bucket>/<key>".
func (s *S3LogStore) Put(ctx context.Context, key string, data []byte) (string, error) {
	if err := s.ensureBucket(ctx); err != nil {
		return "", err
	}
	client, bucket, err := s.client(ctx, storagev1.DataAccess_DATA_ACCESS_WRITE)
	if err != nil {
		return "", err
	}
	if _, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), Body: bytes.NewReader(data),
	}); err != nil {
		return "", fmt.Errorf("put log object: %w", err)
	}
	return fmt.Sprintf("s3://%s/%s", bucket, key), nil
}

// Get returns the object stored under key, or ErrLogNotFound when it is absent.
func (s *S3LogStore) Get(ctx context.Context, key string) ([]byte, error) {
	client, bucket, err := s.client(ctx, storagev1.DataAccess_DATA_ACCESS_READ)
	if err != nil {
		return nil, err
	}
	out, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		// A missing bucket means nothing was ever archived (it is created on the
		// first Put), which is the same answer as a missing object.
		// GetObject models NoSuchKey only, so a missing bucket arrives as a bare API error.
		if isMissingObjectOrBucket(err) {
			return nil, ErrLogNotFound
		}
		return nil, fmt.Errorf("get log object: %w", err)
	}
	defer func() { _ = out.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(out.Body, maxLogReadBytes))
	if err != nil {
		return nil, fmt.Errorf("read log object: %w", err)
	}
	return data, nil
}

// Delete removes the object; S3 reports success for a missing key. A missing
// bucket is success too: it is created on the first Put, so a Build that never
// archived a log (it failed early, or archiving is newly enabled) would
// otherwise hold its finalizer until the cleanup timeout.
func (s *S3LogStore) Delete(ctx context.Context, key string) error {
	client, bucket, err := s.client(ctx, storagev1.DataAccess_DATA_ACCESS_DELETE)
	if err != nil {
		return err
	}
	if _, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}); err != nil {
		if isMissingObjectOrBucket(err) {
			return nil
		}
		return fmt.Errorf("delete log object: %w", err)
	}
	return nil
}

// isMissingObjectOrBucket reports the S3 answers meaning there is nothing stored
// under the key. Some operations model NoSuchKey only, so a missing bucket
// arrives as a bare API error.
func isMissingObjectOrBucket(err error) bool {
	return s3util.HasErrorCode(err, "NoSuchKey", "NoSuchBucket")
}

func (s *S3LogStore) ensureBucket(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ensured {
		return nil
	}
	// Versioning stays off: the finalizer deletes the object for real, and a
	// versioned bucket would keep every deleted log forever.
	if _, err := s.storage.EnsureSystemBucket(ctx, &storagev1.EnsureSystemBucketRequest{Purpose: LogsBucketPurpose}); err != nil {
		return fmt.Errorf("ensure %q system bucket: %w", LogsBucketPurpose, err)
	}
	s.ensured = true
	return nil
}

func (s *S3LogStore) client(ctx context.Context, access storagev1.DataAccess) (*s3.Client, string, error) {
	creds, err := s.storage.GetSystemBucketCredentials(ctx, &storagev1.GetSystemBucketCredentialsRequest{
		Purpose: LogsBucketPurpose, Accesses: []storagev1.DataAccess{access},
	})
	if err != nil {
		return nil, "", fmt.Errorf("get %q bucket credentials: %w", LogsBucketPurpose, err)
	}
	return s3util.NewClient(s.endpoint, s3Region, creds.GetAccessKeyId(), creds.GetSecretAccessKey(), creds.GetSessionToken(), s.s3Options...), creds.GetPhysicalBucket(), nil
}
