package storage

import (
	"errors"
	"fmt"
)

var (
	// ErrInvalidArgument wraps every input-validation failure.
	ErrInvalidArgument = errors.New("storage: invalid argument")
	// ErrBucketNotFound means the bucket does not exist in the project. A bucket
	// that is already being purged, or whose spec names another project, is
	// reported the same way so ids do not leak.
	ErrBucketNotFound = errors.New("storage: bucket not found")
	// ErrBucketAlreadyExists means the project already has a bucket of that name.
	ErrBucketAlreadyExists = errors.New("storage: bucket already exists")
	// ErrBucketQuotaExceeded means the project is at its bucket-count limit
	// (the ResourceQuota in its storage Namespace). Buckets pending soft
	// deletion still count until they are purged.
	ErrBucketQuotaExceeded = errors.New("storage: project bucket quota exceeded")
	// ErrConflict means a Bucket kept changing under an update (the controller
	// writes the same object), so the update gave up; the caller can retry.
	ErrConflict = errors.New("storage: bucket was modified concurrently; read it again, then retry")
	// ErrBucketNotReady means storage-controller has not provisioned the bucket yet.
	ErrBucketNotReady = errors.New("storage: bucket not provisioned yet")
	// ErrCredentialsUnavailable means the STS backend is not configured or failed.
	ErrCredentialsUnavailable = errors.New("storage: credential issuing unavailable")
	// ErrSystemBucketsUnavailable means no SeaweedFS management backend is
	// configured, so system buckets cannot be created (ADR-0092).
	ErrSystemBucketsUnavailable = errors.New("storage: system buckets unavailable")
)

// errNoServiceName is returned to a trusted caller whose token carries no
// service name: the name is its bucket namespace, so it cannot proceed.
var errNoServiceName = errors.New("storage: caller has no service name")

func invalidArgument(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}
