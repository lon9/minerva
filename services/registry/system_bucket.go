package registry

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/grpc"

	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

const (
	// BlobsBucketPurpose is the purpose registry passes to
	// StoragePlatformAdminService; Storage derives the bucket name
	// sys-registry-blobs from it and the caller's service name (ADR-0092).
	BlobsBucketPurpose = "blobs"

	defaultBucketRetryInterval = 10 * time.Second
)

// systemBucketClient is the subset of storagev1.StoragePlatformAdminServiceClient
// BucketEnsurer needs.
type systemBucketClient interface {
	EnsureSystemBucket(ctx context.Context, in *storagev1.EnsureSystemBucketRequest, opts ...grpc.CallOption) (*storagev1.EnsureSystemBucketResponse, error)
}

// BucketEnsurer makes sure zot's blob bucket exists in Storage Service. Storage
// knows nothing about the registry, so registry-admin creates its own bucket
// (ADR-0092). Versioning stays off: zot's GC deletes blobs, and a versioned
// bucket would keep every deleted blob forever.
type BucketEnsurer struct {
	client        systemBucketClient
	logger        *slog.Logger
	retryInterval time.Duration
}

// BucketEnsurerOption customises a BucketEnsurer.
type BucketEnsurerOption func(*BucketEnsurer)

// WithBucketRetryInterval sets the wait between failed Run attempts.
func WithBucketRetryInterval(d time.Duration) BucketEnsurerOption {
	return func(e *BucketEnsurer) { e.retryInterval = d }
}

func NewBucketEnsurer(client systemBucketClient, logger *slog.Logger, opts ...BucketEnsurerOption) *BucketEnsurer {
	e := &BucketEnsurer{client: client, logger: logger, retryInterval: defaultBucketRetryInterval}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// Ensure creates the blob bucket if needed (idempotent) and returns its name.
func (e *BucketEnsurer) Ensure(ctx context.Context) (string, error) {
	resp, err := e.client.EnsureSystemBucket(ctx, &storagev1.EnsureSystemBucketRequest{Purpose: BlobsBucketPurpose})
	if err != nil {
		return "", fmt.Errorf("registry: ensure %q system bucket: %w", BlobsBucketPurpose, err)
	}
	return resp.GetBucketName(), nil
}

// Run retries Ensure until it succeeds or ctx ends. Storage being down must not
// stop registry-admin from starting (ADR-0092 Decision 9): the token endpoint
// and repository API never touch the bucket, only zot does.
func (e *BucketEnsurer) Run(ctx context.Context) {
	for {
		name, err := e.Ensure(ctx)
		if err == nil {
			e.logger.InfoContext(ctx, "registry-admin: system bucket ready", "bucket", name)
			return
		}
		e.logger.WarnContext(ctx, "registry-admin: ensuring system bucket failed; will retry", "error", err, "retry_in", e.retryInterval)
		select {
		case <-ctx.Done():
			return
		case <-time.After(e.retryInterval):
		}
	}
}
