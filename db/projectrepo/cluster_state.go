package projectrepo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// bundledClusterFingerprint is what the migration seeds for the "default"
// cluster: a check that holds whatever its connection fields become, so the
// single-cluster setup needs no extra step. Recording a real check replaces it.
const bundledClusterFingerprint = "bundled"

// Postgres's check_violation and foreign_key_violation.
const (
	sqlStateCheckViolation      = "23514"
	sqlStateForeignKeyViolation = "23503"
)

var (
	// ErrClusterTransition is returned by SetState for a change the table below
	// does not allow.
	ErrClusterTransition = errors.New("projectrepo: workload cluster cannot change to this state")
	// ErrClusterNotVerified is returned by SetState when a cluster without a
	// current acceptance check would become ACTIVE.
	ErrClusterNotVerified = errors.New("projectrepo: workload cluster has no current acceptance check")
	// ErrStaleFingerprint is returned by RecordVerification when the checked
	// connection fields are not the cluster's current ones.
	ErrStaleFingerprint = errors.New("projectrepo: the checked connection fields are not the cluster's current ones")
	// ErrInvalidClusterLimits is returned by UpdateLimits for a negative line or
	// a placement line above its capacity line.
	ErrInvalidClusterLimits = errors.New("projectrepo: cluster lines must not be negative, and a placement line must not exceed its capacity line")
	// ErrClusterChanged is returned when the cluster changed while it was being
	// updated; the caller may try again.
	ErrClusterChanged = errors.New("projectrepo: workload cluster changed concurrently")
	// ErrClusterNotRemovable is returned by Remove for a cluster that has left
	// STANDBY or that a Project refers to.
	ErrClusterNotRemovable = errors.New("projectrepo: only a STANDBY workload cluster that never took a Project can be removed")
)

// clusterTransitions lists the states each state may change to
// (docs/design/cluster-autoscaling-design.md 4.1). Nothing returns to STANDBY:
// that state means the cluster never took a Project.
var clusterTransitions = map[ClusterState][]ClusterState{
	ClusterStandby:  {ClusterActive, ClusterDraining},
	ClusterActive:   {ClusterDraining},
	ClusterDraining: {ClusterActive},
}

// ConnectionFingerprint digests the connection fields configuration owns. An
// acceptance check is recorded against it, so changing any of them voids the
// check. It does not cover what changes outside those fields, such as a
// renewed certificate or an upgraded component.
func (c Cluster) ConnectionFingerprint() string {
	// NUL cannot appear in any of the fields, so no two sets collide.
	sum := sha256.Sum256([]byte(strings.Join([]string{c.Arch, c.APIServerURL, c.OIDCIssuer, c.JWKSURL}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Verified reports whether the cluster's acceptance check still counts.
func (c Cluster) Verified() bool {
	return c.VerifiedFingerprint == bundledClusterFingerprint ||
		(c.VerifiedFingerprint != "" && c.VerifiedFingerprint == c.ConnectionFingerprint())
}

// sameAsRead guards a write on the fields a decision was based on. Its
// placeholders are $2 to $6.
const sameAsRead = ` AND arch = $2 AND api_server_url = $3 AND oidc_issuer = $4 AND jwks_url = $5 AND state = $6`

func (c Cluster) readArgs() []any {
	return []any{c.ID, c.Arch, c.APIServerURL, c.OIDCIssuer, c.JWKSURL, c.State}
}

// SetState moves the cluster to state and returns the state it had. Asking for
// the state it already has changes nothing and succeeds, so a command can be
// run again. ErrNotFound, ErrClusterTransition, ErrClusterNotVerified or
// ErrClusterChanged.
func (r *ClusterRepository) SetState(ctx context.Context, id string, state ClusterState) (ClusterState, error) {
	c, err := r.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if c.State == state {
		return c.State, nil
	}
	if !slices.Contains(clusterTransitions[c.State], state) {
		return c.State, fmt.Errorf("%w: %s to %s", ErrClusterTransition, c.State, state)
	}
	if state == ClusterActive && !c.Verified() {
		return c.State, ErrClusterNotVerified
	}
	args := append(c.readArgs(), state, c.VerifiedFingerprint)
	tag, err := r.db.Exec(ctx,
		`UPDATE clusters SET state = $7 WHERE id = $1 AND verified_fingerprint = $8`+sameAsRead, args...)
	if err != nil {
		return c.State, fmt.Errorf("projectrepo: set cluster state: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return c.State, ErrClusterChanged
	}
	return c.State, nil
}

// RecordVerification records that the cluster passed the acceptance check run
// against the connection fields fingerprint digests, and returns the cluster.
// ErrNotFound, ErrStaleFingerprint or ErrClusterChanged.
func (r *ClusterRepository) RecordVerification(ctx context.Context, id, fingerprint string) (Cluster, error) {
	c, err := r.Get(ctx, id)
	if err != nil {
		return Cluster{}, err
	}
	if fingerprint != c.ConnectionFingerprint() {
		return Cluster{}, ErrStaleFingerprint
	}
	args := append(c.readArgs(), fingerprint)
	updated, err := scanCluster(r.db.QueryRow(ctx,
		`UPDATE clusters SET verified_at = now(), verified_fingerprint = $7 WHERE id = $1`+sameAsRead+
			` RETURNING `+clusterColumns, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return Cluster{}, ErrClusterChanged
	}
	if err != nil {
		return Cluster{}, fmt.Errorf("projectrepo: record cluster verification: %w", err)
	}
	return updated, nil
}

// ClusterLimits is a change to a cluster's lines; a nil line stays as it is.
type ClusterLimits struct {
	PlacementUnits    *int
	CapacityUnits     *int
	FunctionPlacement *int
	FunctionCapacity  *int
}

// UpdateLimits changes the given lines and returns the cluster. A capacity line
// may go below what is already reserved: nothing is taken back, and further
// reservations are refused. ErrNotFound or ErrInvalidClusterLimits.
func (r *ClusterRepository) UpdateLimits(ctx context.Context, id string, limits ClusterLimits) (Cluster, error) {
	c, err := scanCluster(r.db.QueryRow(ctx,
		`UPDATE clusters SET
		   placement_units = COALESCE($2::int, placement_units),
		   capacity_units = COALESCE($3::int, capacity_units),
		   function_placement = COALESCE($4::int, function_placement),
		   function_capacity = COALESCE($5::int, function_capacity)
		 WHERE id = $1 RETURNING `+clusterColumns,
		id, limits.PlacementUnits, limits.CapacityUnits, limits.FunctionPlacement, limits.FunctionCapacity))
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Cluster{}, ErrNotFound
	case errors.As(err, &pgErr) && pgErr.Code == sqlStateCheckViolation:
		return Cluster{}, ErrInvalidClusterLimits
	case err != nil:
		return Cluster{}, fmt.Errorf("projectrepo: update cluster lines: %w", err)
	}
	return c, nil
}

// Remove takes a cluster that never took a Project out of the registry
// (ADR-0147). One statement decides, so it cannot remove a cluster that is
// being activated. The startup sync registers a cluster again while the
// configuration has it. ErrNotFound or ErrClusterNotRemovable.
func (r *ClusterRepository) Remove(ctx context.Context, id string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM clusters WHERE id = $1 AND state = $2`, id, ClusterStandby)
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr) && pgErr.Code == sqlStateForeignKeyViolation:
		return fmt.Errorf("%w: a Project refers to it", ErrClusterNotRemovable)
	case err != nil:
		return fmt.Errorf("projectrepo: remove cluster %s: %w", id, err)
	case tag.RowsAffected() > 0:
		return nil
	}
	c, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: it is %s", ErrClusterNotRemovable, c.State)
}

// Drain takes the cluster out of placement whatever state it is in. The startup
// sync uses it for a cluster the installation says it never places on.
func (r *ClusterRepository) Drain(ctx context.Context, id string) error {
	if _, err := r.db.Exec(ctx, `UPDATE clusters SET state = $2 WHERE id = $1`, id, ClusterDraining); err != nil {
		return fmt.Errorf("projectrepo: drain cluster %s: %w", id, err)
	}
	return nil
}
