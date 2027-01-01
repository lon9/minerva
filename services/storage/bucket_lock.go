package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	// lockedWorkTimeout bounds the work done while a bucket is held. It is shorter than
	// lockDuration, so a holder stops writing before another may take the lock over.
	lockedWorkTimeout = 20 * time.Second
	lockDuration      = 30 * time.Second
	lockRetry         = 100 * time.Millisecond
	lockNamePrefix    = "lifecycle-"
)

// LeaseLocker is a BucketLocker over Kubernetes Leases: one Lease per bucket, held while it
// exists. The Lease of a holder that died is taken over after lockDuration.
type LeaseLocker struct {
	client    client.Client
	namespace string
}

// NewLeaseLocker keeps the Leases in namespace.
func NewLeaseLocker(c client.Client, namespace string) *LeaseLocker {
	return &LeaseLocker{client: c, namespace: namespace}
}

// Lock implements BucketLocker. It waits until the bucket is free or ctx ends.
func (l *LeaseLocker) Lock(ctx context.Context, bucket string) (func(context.Context), error) {
	key := types.NamespacedName{Namespace: l.namespace, Name: lockNamePrefix + bucket}
	holder := uuid.NewString()
	for {
		lease, err := l.acquire(ctx, key, holder)
		if err != nil {
			return nil, err
		}
		if lease != nil {
			return func(ctx context.Context) { l.release(ctx, lease) }, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("wait for lease %s: %w", key, ctx.Err())
		case <-time.After(lockRetry):
		}
	}
}

// acquire returns the Lease it took, or nil while another holder has it.
func (l *LeaseLocker) acquire(ctx context.Context, key types.NamespacedName, holder string) (*coordinationv1.Lease, error) {
	seconds, now := int32(lockDuration/time.Second), metav1.NewMicroTime(time.Now())
	spec := coordinationv1.LeaseSpec{HolderIdentity: &holder, LeaseDurationSeconds: &seconds, RenewTime: &now}
	lease := &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Namespace: key.Namespace, Name: key.Name}, Spec: spec}
	err := l.client.Create(ctx, lease)
	if err == nil {
		return lease, nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return nil, fmt.Errorf("create lease %s: %w", key, err)
	}
	var held coordinationv1.Lease
	if err := l.client.Get(ctx, key, &held); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read lease %s: %w", key, err)
	}
	if !expired(held.Spec) {
		return nil, nil
	}
	// The resourceVersion of the read makes only one of the waiters take it over.
	held.Spec = spec
	if err := l.client.Update(ctx, &held); err != nil {
		if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("take over lease %s: %w", key, err)
	}
	return &held, nil
}

func expired(spec coordinationv1.LeaseSpec) bool {
	if spec.RenewTime == nil || spec.LeaseDurationSeconds == nil {
		return true
	}
	return time.Since(spec.RenewTime.Time) > time.Duration(*spec.LeaseDurationSeconds)*time.Second
}

// release deletes the Lease unless someone took it over. A failure is left to expiry.
func (l *LeaseLocker) release(ctx context.Context, lease *coordinationv1.Lease) {
	ctx, cancel := context.WithTimeout(ctx, lockRetry*50)
	defer cancel()
	uid, version := lease.UID, lease.ResourceVersion
	_ = l.client.Delete(ctx, lease, client.Preconditions{UID: &uid, ResourceVersion: &version})
}
