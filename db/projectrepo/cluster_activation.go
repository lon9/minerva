package projectrepo

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// autoActivationLockKey serialises AutoActivate across project-admin replicas
// (deletionLockKey is the other key of this database).
const autoActivationLockKey int64 = 7400002

// ChooseSpare picks the cluster to activate from the clusters in registration
// order and what each has reserved, or returns "" to change nothing. It is
// called with the activation lock held and must not touch the database.
type ChooseSpare func(clusters []Cluster, reserved map[string]ClusterUsage) string

// AutoActivate runs one judgement of the automatic activation (ADR-0146
// section 3): it reads the clusters, lets choose pick one and makes it ACTIVE,
// all in one transaction that holds a lock. So replicas judging at once see
// each other's activation and one shortage activates one spare. Only a verified
// STANDBY cluster can be chosen. It reports whether a cluster was activated.
// ErrNotFound, ErrClusterTransition, ErrClusterNotVerified or
// ErrClusterChanged.
func (r *ClusterRepository) AutoActivate(ctx context.Context, choose ChooseSpare) (Cluster, bool, error) {
	beginner, ok := r.db.(interface {
		Begin(context.Context) (pgx.Tx, error)
	})
	if !ok {
		return Cluster{}, false, errors.New("projectrepo: automatic activation needs a connection that can start a transaction")
	}
	var activated Cluster
	err := pgx.BeginFunc(ctx, beginner, func(tx pgx.Tx) error {
		var err error
		activated, err = (&ClusterRepository{db: tx}).activateChosen(ctx, choose)
		return err
	})
	if err != nil {
		return Cluster{}, false, err
	}
	return activated, activated.ID != "", nil
}

// activateChosen is AutoActivate inside its transaction. The lock comes first:
// under READ COMMITTED the reads after it see what the previous holder
// committed.
func (r *ClusterRepository) activateChosen(ctx context.Context, choose ChooseSpare) (Cluster, error) {
	if _, err := r.db.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, autoActivationLockKey); err != nil {
		return Cluster{}, fmt.Errorf("projectrepo: lock automatic activation: %w", err)
	}
	clusters, err := r.List(ctx)
	if err != nil {
		return Cluster{}, err
	}
	reserved, err := r.ReservedUsage(ctx)
	if err != nil {
		return Cluster{}, err
	}
	id := choose(clusters, reserved)
	if id == "" {
		return Cluster{}, nil
	}
	c, err := r.Get(ctx, id)
	if err != nil {
		return Cluster{}, err
	}
	if c.State != ClusterStandby {
		return Cluster{}, fmt.Errorf("%w: only a STANDBY cluster is activated automatically, %s is %s", ErrClusterTransition, id, c.State)
	}
	if !c.Verified() {
		return Cluster{}, ErrClusterNotVerified
	}
	// An operator does not take the lock, so the write is guarded like SetState's.
	args := append(c.readArgs(), ClusterActive, c.VerifiedFingerprint)
	updated, err := scanCluster(r.db.QueryRow(ctx,
		`UPDATE clusters SET state = $7, auto_activated_at = now() WHERE id = $1 AND verified_fingerprint = $8`+sameAsRead+
			` RETURNING `+clusterColumns, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Cluster{}, ErrClusterChanged
	}
	if err != nil {
		return Cluster{}, fmt.Errorf("projectrepo: activate cluster %s: %w", id, err)
	}
	return updated, nil
}
