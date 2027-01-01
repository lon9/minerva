package projectrepo

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ClusterState says whether a workload cluster accepts new Projects (ADR-0097,
// ADR-0146). The allowed changes are in cluster_state.go.
type ClusterState string

const (
	// ClusterStandby is a registered spare that has never taken a Project.
	ClusterStandby  ClusterState = "STANDBY"
	ClusterActive   ClusterState = "ACTIVE"
	ClusterDraining ClusterState = "DRAINING"
)

// Cluster mirrors one row of the clusters table (ADR-0097): a workload
// cluster Projects are placed on. Configuration owns ID, Arch and the
// endpoints; the table owns everything else (ADR-0146).
type Cluster struct {
	ID string
	// Arch is the CPU architecture of the cluster's nodes (pkg/clusterarch,
	// ADR-0144).
	Arch string
	// APIServerURL is where admin-side services reach the cluster's
	// kube-apiserver.
	APIServerURL string
	// OIDCIssuer and JWKSURL let IAM verify Workload Identity tokens the
	// cluster issues.
	OIDCIssuer string
	JWKSURL    string
	State      ClusterState
	// PlacementUnits and CapacityUnits are the two lines of ADR-0146, counted
	// as the sum of the cluster's live Projects' reserved quota (see
	// QuotaRepository): at PlacementUnits no new Project is placed on the
	// cluster, and a reservation that would pass CapacityUnits is refused.
	PlacementUnits int
	CapacityUnits  int
	// FunctionPlacement and FunctionCapacity are the same two lines for the
	// number of reserved Functions alone.
	FunctionPlacement int
	FunctionCapacity  int
	// VerifiedAt and VerifiedFingerprint record the last passed acceptance
	// check (zero and empty when there is none); see Verified.
	VerifiedAt          time.Time
	VerifiedFingerprint string
	// AutoActivatedAt is when project-admin last activated the cluster by
	// itself (zero when it never did); see AutoActivate.
	AutoActivatedAt time.Time
}

// ClusterUsage is what a cluster's live Projects have reserved.
type ClusterUsage struct {
	// Units is the sum over every kind, Functions included.
	Units     int
	Functions int
}

const clusterColumns = `id, arch, api_server_url, oidc_issuer, jwks_url, state,
	placement_units, capacity_units, function_placement, function_capacity,
	verified_at, verified_fingerprint, auto_activated_at`

func scanCluster(row pgx.Row) (Cluster, error) {
	var c Cluster
	var verifiedAt, autoActivatedAt *time.Time
	err := row.Scan(&c.ID, &c.Arch, &c.APIServerURL, &c.OIDCIssuer, &c.JWKSURL, &c.State,
		&c.PlacementUnits, &c.CapacityUnits, &c.FunctionPlacement, &c.FunctionCapacity,
		&verifiedAt, &c.VerifiedFingerprint, &autoActivatedAt)
	if verifiedAt != nil {
		c.VerifiedAt = *verifiedAt
	}
	if autoActivatedAt != nil {
		c.AutoActivatedAt = *autoActivatedAt
	}
	return c, err
}

type ClusterRepository struct {
	db querier
}

func NewClusterRepository(db querier) *ClusterRepository {
	return &ClusterRepository{db: db}
}

// Register is the startup sync of one configured cluster. A new cluster starts
// STANDBY and unverified, with c's lines as their initial values; c.State and
// the verification fields are ignored. For a registered one only Arch and the
// endpoints are replaced, so a restart never undoes what an operator did. The
// row keeps its position, so the sync never reorders fill-first.
func (r *ClusterRepository) Register(ctx context.Context, c Cluster) error {
	_, err := r.db.Exec(ctx,
		`INSERT INTO clusters (id, arch, api_server_url, oidc_issuer, jwks_url,
		   placement_units, capacity_units, function_placement, function_capacity)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		 ON CONFLICT (id) DO UPDATE SET
		   arch = EXCLUDED.arch,
		   api_server_url = EXCLUDED.api_server_url,
		   oidc_issuer = EXCLUDED.oidc_issuer,
		   jwks_url = EXCLUDED.jwks_url`,
		c.ID, c.Arch, c.APIServerURL, c.OIDCIssuer, c.JWKSURL,
		c.PlacementUnits, c.CapacityUnits, c.FunctionPlacement, c.FunctionCapacity)
	if err != nil {
		return fmt.Errorf("projectrepo: register cluster %s: %w", c.ID, err)
	}
	return nil
}

func (r *ClusterRepository) Get(ctx context.Context, id string) (Cluster, error) {
	c, err := scanCluster(r.db.QueryRow(ctx, `SELECT `+clusterColumns+` FROM clusters WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Cluster{}, ErrNotFound
	}
	if err != nil {
		return Cluster{}, fmt.Errorf("projectrepo: get cluster: %w", err)
	}
	return c, nil
}

// List returns every registered cluster in fill-first (registration) order.
func (r *ClusterRepository) List(ctx context.Context) ([]Cluster, error) {
	rows, err := r.db.Query(ctx, `SELECT `+clusterColumns+` FROM clusters ORDER BY position`)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: list clusters: %w", err)
	}
	defer rows.Close()

	var clusters []Cluster
	for rows.Next() {
		c, err := scanCluster(rows)
		if err != nil {
			return nil, fmt.Errorf("projectrepo: scan cluster: %w", err)
		}
		clusters = append(clusters, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: list clusters: %w", err)
	}
	return clusters, nil
}

// ReservedUsage returns, for every registered cluster, what its live (not
// DELETED) Projects have reserved: the same sums Create and Reserve compare
// against the cluster's lines. A cluster with nothing reserved is present with
// the zero value.
func (r *ClusterRepository) ReservedUsage(ctx context.Context) (map[string]ClusterUsage, error) {
	rows, err := r.db.Query(ctx,
		`SELECT c.id, COALESCE(SUM(q.reserved), 0)::int,
		   COALESCE(SUM(q.reserved) FILTER (WHERE q.kind = 'function'), 0)::int
		 FROM clusters c
		 LEFT JOIN projects p ON p.cluster_id = c.id AND p.state <> 'DELETED'
		 LEFT JOIN project_quotas q ON q.project_id = p.id
		 GROUP BY c.id`)
	if err != nil {
		return nil, fmt.Errorf("projectrepo: reserved usage: %w", err)
	}
	defer rows.Close()

	reserved := map[string]ClusterUsage{}
	for rows.Next() {
		var id string
		var usage ClusterUsage
		if err := rows.Scan(&id, &usage.Units, &usage.Functions); err != nil {
			return nil, fmt.Errorf("projectrepo: scan reserved usage: %w", err)
		}
		reserved[id] = usage
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("projectrepo: reserved usage: %w", err)
	}
	return reserved, nil
}
