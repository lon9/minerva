package storage

import (
	"context"
	"fmt"
	"strings"
	"time"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// SystemBucketBackend is the part of the SeaweedFS management surface
// SystemBucketService needs. *seaweedfs.S3Backend satisfies it (and so does
// BucketBackend's subset): EnsureBucket treats an existing bucket as success.
type SystemBucketBackend interface {
	EnsureBucket(ctx context.Context, physicalName string) error
	EnableVersioning(ctx context.Context, physicalName string) error
	// ExpirePrefix adds a rule expiring everything under prefix after days; idempotent.
	ExpirePrefix(ctx context.Context, physicalName, prefix string, days int32) error
}

// SystemBucketService creates and issues credentials for internal system
// buckets (ADR-0092). It knows nothing about who its callers are: every bucket
// name is derived from the caller's verified service name, so a service can
// only ever reach its own namespace.
type SystemBucketService struct {
	backend SystemBucketBackend
	issuer  CredentialIssuer
	locker  BucketLocker
}

// NewSystemBucketService wires a SystemBucketService. A nil backend makes
// Ensure report ErrSystemBucketsUnavailable and a nil issuer makes Credentials
// report ErrCredentialsUnavailable, so a deployment without SeaweedFS access
// degrades to "unavailable" instead of failing to start.
func NewSystemBucketService(backend SystemBucketBackend, issuer CredentialIssuer, opts ...SystemBucketOption) *SystemBucketService {
	s := &SystemBucketService{backend: backend, issuer: issuer}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// SystemBucketOption configures a SystemBucketService.
type SystemBucketOption func(*SystemBucketService)

// BucketLocker holds a bucket across replicas. The release is safe to call with a context
// that outlived the one of Lock.
type BucketLocker interface {
	Lock(ctx context.Context, bucket string) (release func(context.Context), err error)
}

// WithBucketLocker serializes the changes to a bucket's lifecycle rules: S3 can only replace
// them as a whole, so two writers would drop each other's rule.
func WithBucketLocker(l BucketLocker) SystemBucketOption {
	return func(s *SystemBucketService) { s.locker = l }
}

// Ensure creates the bucket of (serviceName, purpose) if it does not exist and
// returns its physical name. It is idempotent. Versioning is only ever turned
// on, never off (ADR-0065 Decision 2).
func (s *SystemBucketService) Ensure(ctx context.Context, serviceName, purpose string, versioning bool) (string, error) {
	name, err := SystemBucketName(serviceName, purpose)
	if err != nil {
		return "", err
	}
	if s.backend == nil {
		return "", ErrSystemBucketsUnavailable
	}
	if err := s.backend.EnsureBucket(ctx, name); err != nil {
		return "", fmt.Errorf("storage: ensure system bucket %q: %w", name, err)
	}
	if versioning {
		if err := s.backend.EnableVersioning(ctx, name); err != nil {
			return "", fmt.Errorf("storage: enable versioning on system bucket %q: %w", name, err)
		}
	}
	return name, nil
}

// Credentials issues temporary credentials limited to the caller's own bucket
// of that purpose and the requested accesses. It does not check that the
// bucket exists: callers Ensure it first, and an STS credential for an absent
// bucket grants nothing.
func (s *SystemBucketService) Credentials(ctx context.Context, serviceName, purpose, prefix string, accesses []DataAccess) (Credentials, error) {
	name, err := SystemBucketName(serviceName, purpose)
	if err != nil {
		return Credentials{}, err
	}
	var policy string
	if prefix == "" {
		policy, err = SessionPolicy(name, accesses)
	} else {
		policy, err = SessionPolicyForPrefix(name, prefix, accesses)
	}
	if err != nil {
		return Credentials{}, err
	}
	if s.issuer == nil {
		return Credentials{}, ErrCredentialsUnavailable
	}
	creds, err := s.issuer.AssumeRole(ctx, policy, CredentialLifetime)
	if err != nil {
		return Credentials{}, fmt.Errorf("%w: %v", ErrCredentialsUnavailable, err)
	}
	creds.PhysicalBucket = name
	return creds, nil
}

// ExpirePrefix schedules everything under prefix in the caller's bucket of that purpose for
// deletion after days (ADR-0118: cleaning up a deleted Database's backups). The prefix must be
// a non-empty "directory" so a mistake cannot expire the whole bucket.
func (s *SystemBucketService) ExpirePrefix(ctx context.Context, serviceName, purpose, prefix string, days int32) error {
	name, err := SystemBucketName(serviceName, purpose)
	if err != nil {
		return err
	}
	if prefix == "" || !strings.HasSuffix(prefix, "/") {
		return invalidArgument("prefix must be non-empty and end with \"/\"")
	}
	if days < 1 {
		return invalidArgument("expire_after_days must be at least 1")
	}
	if s.backend == nil {
		return ErrSystemBucketsUnavailable
	}
	if s.locker != nil {
		release, err := s.locker.Lock(ctx, name)
		if err != nil {
			return fmt.Errorf("storage: lock system bucket %q: %w", name, err)
		}
		// The caller's context may be over by now; the lock must still be given back.
		defer release(context.WithoutCancel(ctx))
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, lockedWorkTimeout)
		defer cancel()
	}
	if err := s.backend.ExpirePrefix(ctx, name, prefix, days); err != nil {
		return fmt.Errorf("storage: expire prefix %q of system bucket %q: %w", prefix, name, err)
	}
	return nil
}

// NewDefaultCellSystemBucketService backs system buckets with the `default`
// cell (ADR-0148: system buckets are never spread over cells). The cell is
// resolved on every call, so a registered or rotated cell is picked up without
// a restart, and a missing cell is ErrSystemBucketsUnavailable-like at call time.
func NewDefaultCellSystemBucketService(cells CellResolver, opts ...SystemBucketOption) *SystemBucketService {
	d := defaultCell{cells: cells}
	return NewSystemBucketService(d, d, opts...)
}

type defaultCell struct{ cells CellResolver }

func (d defaultCell) get(ctx context.Context) (CellClient, error) {
	c, err := d.cells.Get(ctx, paasv1beta1.DefaultStorageCell)
	if err != nil {
		return CellClient{}, fmt.Errorf("%w: %v", ErrSystemBucketsUnavailable, err)
	}
	return c, nil
}

func (d defaultCell) EnsureBucket(ctx context.Context, name string) error {
	c, err := d.get(ctx)
	if err != nil {
		return err
	}
	return c.System.EnsureBucket(ctx, name)
}

func (d defaultCell) EnableVersioning(ctx context.Context, name string) error {
	c, err := d.get(ctx)
	if err != nil {
		return err
	}
	return c.System.EnableVersioning(ctx, name)
}

func (d defaultCell) ExpirePrefix(ctx context.Context, name, prefix string, days int32) error {
	c, err := d.get(ctx)
	if err != nil {
		return err
	}
	return c.System.ExpirePrefix(ctx, name, prefix, days)
}

func (d defaultCell) AssumeRole(ctx context.Context, policy string, lifetime time.Duration) (Credentials, error) {
	c, err := d.get(ctx)
	if err != nil {
		return Credentials{}, err
	}
	creds, err := c.Issuer.AssumeRole(ctx, policy, lifetime)
	if err != nil {
		return Credentials{}, err
	}
	// The build service presigns source uploads for it (ADR-0164).
	creds.S3Endpoint = c.PublicS3Endpoint
	return creds, nil
}
