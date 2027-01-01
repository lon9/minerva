package project

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/clusterarch"
)

// The reservation lines used when a cluster entry does not set them, and how
// far below them the placement lines sit by default, so Projects already placed
// keep room to grow once new placements stop (ADR-0146 section 1). All are
// provisional until the 20,000-Application load measurement.
const (
	// DefaultClusterCapacityUnits is ADR-0097's 50,000-Application target.
	DefaultClusterCapacityUnits    = 50000
	DefaultClusterFunctionCapacity = 3000
	// defaultPlacementPercent derives an unset placement line from its
	// reservation line, so lowering only the latter stays valid.
	defaultPlacementPercent = 80
)

// maxClusterIDLength is the DNS label limit: the cluster ID becomes a label
// of the tenant hostname (ADR-0080 section 6).
const maxClusterIDLength = 63

// dns1035Label is the shape a cluster ID must have to be a hostname label.
var dns1035Label = regexp.MustCompile(`^[a-z]([-a-z0-9]*[a-z0-9])?$`)

// BundledClusterID is the cluster the migration seeds for the single-cluster
// setup, where the Platform's own cluster also runs the workloads.
const BundledClusterID = "default"

// clusterRegistrar is the subset of *projectrepo.ClusterRepository
// SyncClusters needs.
type clusterRegistrar interface {
	Register(ctx context.Context, c projectrepo.Cluster) error
	Drain(ctx context.Context, id string) error
}

// clusterConfig is one entry of the cluster list the operator configures
// (ADR-0097: clusters are registered by configuration, not through an API).
type clusterConfig struct {
	ID                string `json:"id"`
	Arch              string `json:"arch"`
	APIServerURL      string `json:"api_server_url"`
	OIDCIssuer        string `json:"oidc_issuer"`
	JWKSURL           string `json:"jwks_url"`
	PlacementUnits    int    `json:"placement_units"`
	CapacityUnits     int    `json:"capacity_units"`
	FunctionPlacement int    `json:"function_placement"`
	FunctionCapacity  int    `json:"function_capacity"`
}

// ParseClusters parses the JSON array of cluster entries. Empty input means
// no clusters are configured. An unset (or 0) reservation line takes its
// default, and an unset placement line is 80% of its reservation line, rounded
// down; the lines are only a new cluster's initial values. There is no state:
// the database owns it (ADR-0146). Unknown fields are rejected so a typo cannot
// silently leave a cluster at its default.
func ParseClusters(raw string) ([]projectrepo.Cluster, error) {
	if raw == "" {
		return nil, nil
	}
	var entries []clusterConfig
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("project: parse clusters: %w", err)
	}

	seen := make(map[string]bool, len(entries))
	clusters := make([]projectrepo.Cluster, 0, len(entries))
	for i, e := range entries {
		c, err := e.toCluster()
		if err != nil {
			return nil, fmt.Errorf("project: cluster #%d: %w", i, err)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("project: duplicate cluster id %q", c.ID)
		}
		seen[c.ID] = true
		clusters = append(clusters, c)
	}
	return clusters, nil
}

func (e clusterConfig) toCluster() (projectrepo.Cluster, error) {
	if e.ID == "" {
		return projectrepo.Cluster{}, fmt.Errorf("id is required")
	}
	if len(e.ID) > maxClusterIDLength || !dns1035Label.MatchString(e.ID) {
		return projectrepo.Cluster{}, fmt.Errorf("id %q must be a DNS-1035 label of at most %d characters", e.ID, maxClusterIDLength)
	}
	if e.Arch == "" {
		return projectrepo.Cluster{}, fmt.Errorf("arch is required")
	}
	if !clusterarch.Valid(e.Arch) {
		return projectrepo.Cluster{}, fmt.Errorf("arch %q must be amd64 or arm64", e.Arch)
	}
	placement, capacity, err := clusterLines("placement_units", e.PlacementUnits,
		"capacity_units", e.CapacityUnits, DefaultClusterCapacityUnits)
	if err != nil {
		return projectrepo.Cluster{}, err
	}
	functionPlacement, functionCapacity, err := clusterLines("function_placement", e.FunctionPlacement,
		"function_capacity", e.FunctionCapacity, DefaultClusterFunctionCapacity)
	if err != nil {
		return projectrepo.Cluster{}, err
	}
	for field, raw := range map[string]string{"api_server_url": e.APIServerURL, "jwks_url": e.JWKSURL} {
		if err := validateHTTPURL(raw); err != nil {
			return projectrepo.Cluster{}, fmt.Errorf("%s: %w", field, err)
		}
	}
	return projectrepo.Cluster{
		ID:                e.ID,
		Arch:              e.Arch,
		APIServerURL:      e.APIServerURL,
		OIDCIssuer:        e.OIDCIssuer,
		JWKSURL:           e.JWKSURL,
		PlacementUnits:    placement,
		CapacityUnits:     capacity,
		FunctionPlacement: functionPlacement,
		FunctionCapacity:  functionCapacity,
	}, nil
}

// clusterLines applies the defaults to one dimension's pair of lines and checks
// that placement stops no later than reservations do. The field names are only
// for the errors.
func clusterLines(placementField string, placement int, capacityField string, capacity, defaultCapacity int) (int, int, error) {
	if placement < 0 {
		return 0, 0, fmt.Errorf("%s %d must not be negative", placementField, placement)
	}
	if capacity < 0 {
		return 0, 0, fmt.Errorf("%s %d must not be negative", capacityField, capacity)
	}
	if capacity == 0 {
		capacity = defaultCapacity
	}
	if placement == 0 {
		placement = capacity * defaultPlacementPercent / 100
	}
	if placement > capacity {
		return 0, 0, fmt.Errorf("%s %d must not exceed %s %d", placementField, placement, capacityField, capacity)
	}
	return placement, capacity, nil
}

// validateHTTPURL accepts an empty value (not set yet) or an http(s) URL.
func validateHTTPURL(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q must be an http(s) URL", raw)
	}
	return nil
}

// SyncClusters registers every configured cluster; a new one starts STANDBY and
// an existing one only takes the configured connection fields. With
// defaultUnused, for a Platform that runs no workloads itself, it then drains
// the bundled cluster; it runs before the server listens, so no Project can be
// placed there first. It never deletes: clusters missing from the
// configuration stay registered because existing Projects reference them.
func SyncClusters(ctx context.Context, repo clusterRegistrar, clusters []projectrepo.Cluster, defaultUnused bool) error {
	for _, c := range clusters {
		if err := repo.Register(ctx, c); err != nil {
			return fmt.Errorf("project: sync cluster %s: %w", c.ID, err)
		}
	}
	if defaultUnused {
		if err := repo.Drain(ctx, BundledClusterID); err != nil {
			return fmt.Errorf("project: drain the unused bundled cluster: %w", err)
		}
	}
	return nil
}
