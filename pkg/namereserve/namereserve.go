// Package namereserve makes a name unique within a Namespace by taking a
// reservation before the named object is created (ADR-0130 decision 8).
//
// A list-then-create check cannot do this: two creators can both pass it, and
// ordering them afterwards by creationTimestamp (one-second resolution) cannot
// tell which of two writers of the same second came first, so a creator that
// has already returned success may be joined by a later one that does not yield.
// A reservation is a Lease with a fixed name, and the apiserver's Create is
// atomic, so exactly one creator gets it.
//
// The reservation outlives a crash between reserving and creating the object,
// so it records the name of the object it is for. A reservation whose object
// does not exist and is older than reclaimAfter is dead and is taken over.
package namereserve

import (
	"context"
	"errors"
	"fmt"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

const (
	// reclaimAfter is how long a creator may take between Reserve and creating its
	// object before the reservation counts as abandoned. It only has to exceed one
	// Create call; a dead creator blocks its name for this long at most.
	reclaimAfter = time.Minute
	// maxReclaims bounds the take-over loop against creators that keep racing.
	maxReclaims = 4
)

// ErrTaken means another object holds the name.
var ErrTaken = errors.New("namereserve: name is already reserved")

// HolderExists reports whether the object named holder exists. The package does
// not know the kinds a scope covers (one scope can span Applications and
// Functions), so the caller supplies the lookup.
type HolderExists func(ctx context.Context, holder string) (bool, error)

// Reservation is a name held for one object.
type Reservation struct {
	c     client.Client
	lease *coordinationv1.Lease
}

// leaseName is the name of the Lease that reserves name in scope. Scope and name
// are DNS-1035 labels, so the result is a valid object name.
func leaseName(scope, name string) string { return "name-" + scope + "-" + name }

// Reserve takes name in scope within namespace for the object called holder, to
// be created next. It returns ErrTaken while another object holds the name.
func Reserve(ctx context.Context, c client.Client, namespace, scope, name, holder string, exists HolderExists) (*Reservation, error) {
	key := types.NamespacedName{Namespace: namespace, Name: leaseName(scope, name)}
	for range maxReclaims {
		lease := &coordinationv1.Lease{
			Name: key.Name, Namespace: key.Namespace,
			Spec: coordinationv1.LeaseSpec{HolderIdentity: &holder},
		}
		err := c.Create(ctx, lease)
		if err == nil {
			return &Reservation{c: c, lease: lease}, nil
		}
		if !apierrors.IsAlreadyExists(err) {
			return nil, fmt.Errorf("namereserve: reserve %s: %w", key.Name, err)
		}
		reclaimed, err := reclaimIfDead(ctx, c, key, exists)
		if err != nil {
			return nil, err
		}
		if !reclaimed {
			return nil, ErrTaken
		}
	}
	return nil, ErrTaken
}

// reclaimIfDead deletes the reservation at key when its object does not exist
// and it is old enough that the creator is not still about to create it. It
// reports whether the reservation is gone, so the caller can try to take it.
func reclaimIfDead(ctx context.Context, c client.Client, key types.NamespacedName, exists HolderExists) (bool, error) {
	var held coordinationv1.Lease
	if err := c.Get(ctx, key, &held); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, fmt.Errorf("namereserve: read %s: %w", key.Name, err)
	}
	holder := ""
	if held.Spec.HolderIdentity != nil {
		holder = *held.Spec.HolderIdentity
	}
	found, err := exists(ctx, holder)
	if err != nil {
		return false, fmt.Errorf("namereserve: look up holder %q of %s: %w", holder, key.Name, err)
	}
	if found || time.Since(held.CreationTimestamp.Time) < reclaimAfter {
		return false, nil
	}
	// The UID precondition keeps a late reclaimer from deleting a reservation that a
	// faster one has already replaced.
	uid := held.UID
	err = c.Delete(ctx, &held, client.Preconditions{UID: &uid})
	if err != nil && !apierrors.IsNotFound(err) && !apierrors.IsConflict(err) {
		return false, fmt.Errorf("namereserve: reclaim %s: %w", key.Name, err)
	}
	return true, nil
}

// Attach makes owner the owner of the reservation, so that deleting owner lets
// the garbage collector remove the reservation and free the name. Until then
// the reservation is still correct (its holder exists); it is only not cleaned up.
func (r *Reservation) Attach(ctx context.Context, owner client.Object) error {
	key := client.ObjectKeyFromObject(r.lease)
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current coordinationv1.Lease
		if err := r.c.Get(ctx, key, &current); err != nil {
			return fmt.Errorf("namereserve: read %s: %w", key.Name, err)
		}
		if err := controllerutil.SetOwnerReference(owner, &current, r.c.Scheme()); err != nil {
			return fmt.Errorf("namereserve: own %s: %w", key.Name, err)
		}
		return r.c.Update(ctx, &current)
	})
}

// Release gives the name up, for a creator whose object was not created. It is
// safe to call twice.
func (r *Reservation) Release(ctx context.Context) error {
	uid := r.lease.UID
	err := r.c.Delete(ctx, r.lease, client.Preconditions{UID: &uid})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("namereserve: release %s: %w", r.lease.Name, err)
	}
	return nil
}
