package clustervalues

import (
	"errors"
	"fmt"
	"slices"

	"github.com/lon9/minerva/cli-operator/internal/clusterconfig"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// JoinPlan is what the installation holds once a cluster is joined.
type JoinPlan struct {
	// Inventory includes the joining cluster as its config file describes it.
	// Its entry has no CA yet: join reads that from the cluster.
	Inventory Inventory
	// Registered is the registry the plan was made against.
	Registered []*projectv1.ClusterInfo
	// NewPlatform is the Platform's file to write, nil if there is one.
	NewPlatform *PlatformConnection
}

// PlanJoin checks that the values directory holds every other registered
// cluster and agrees with cfg about the Platform. It writes nothing, so that
// join can refuse before it changes anything. defaultRunsWorkloads may be nil
// once the Platform's file exists.
func PlanJoin(cfg clusterconfig.Config, registered []*projectv1.ClusterInfo, defaultRunsWorkloads *bool) (JoinPlan, error) {
	// The config file speaks for the joining cluster, whose own file may not
	// be written yet, even once it is registered.
	others := slices.DeleteFunc(slices.Clone(registered), func(c *projectv1.ClusterInfo) bool {
		return c.GetClusterId() == cfg.ID
	})
	clusters, clusterErr := loadClusters(cfg.ValuesDir, others, "")
	platform, newPlatform, platformErr := planPlatform(cfg, defaultRunsWorkloads)
	if err := errors.Join(platformErr, clusterErr); err != nil {
		return JoinPlan{}, fmt.Errorf("the values directory %s is not ready for this join:\n%w", cfg.ValuesDir, err)
	}
	if err := checkRegistration(cfg, registered, *platform.DefaultRunsWorkloads); err != nil {
		return JoinPlan{}, fmt.Errorf("this join would change the registry in a way it must not:\n%w", err)
	}
	clusters[cfg.ID] = Connection{
		APIServerURL: cfg.APIServerURL, PublicAddresses: cfg.PublicAddresses,
		TenantDomain: cfg.Domain, Distribution: cfg.Distribution,
	}
	return JoinPlan{Inventory: Inventory{Platform: platform, Clusters: clusters}, Registered: registered,
		NewPlatform: newPlatform}, nil
}

// checkRegistration refuses a run whose registration would move a registered
// cluster, give two clusters one apiserver, or drain a cluster that Projects
// are on.
func checkRegistration(cfg clusterconfig.Config, registered []*projectv1.ClusterInfo, defaultRuns bool) error {
	var problems []error
	for _, c := range registered {
		url := c.GetApiServerUrl()
		switch {
		case c.GetClusterId() != cfg.ID && url == cfg.APIServerURL:
			problems = append(problems, fmt.Errorf("apiServerURL: cluster %s is registered with %s", c.GetClusterId(), url))
		case c.GetClusterId() == cfg.ID && url != cfg.APIServerURL:
			problems = append(problems, fmt.Errorf("apiServerURL: is %s, but the cluster is registered with %s", cfg.APIServerURL, url))
		case c.GetClusterId() == cfg.ID && c.GetJwksUrl() != "" && c.GetJwksUrl() != JWKSURL(url):
			problems = append(problems, fmt.Errorf("the cluster is registered with the jwks_url %s, which join would replace with %s",
				c.GetJwksUrl(), JWKSURL(url)))
		}
		if c.GetClusterId() == BundledClusterID && !defaultRuns && c.GetReservedUnits() > 0 {
			problems = append(problems, fmt.Errorf("defaultRunsWorkloads is false, but %q holds %d reserved unit(s): "+
				"the join would drain it and cut the services off it", BundledClusterID, c.GetReservedUnits()))
		}
	}
	return errors.Join(problems...)
}

// planPlatform is the Platform's file as it stands, or the one to write if
// there is none.
func planPlatform(cfg clusterconfig.Config, defaultRunsWorkloads *bool) (PlatformConnection, *PlatformConnection, error) {
	platform, err := loadPlatform(cfg.ValuesDir)
	switch {
	case errors.Is(err, errMissing) && defaultRunsWorkloads == nil:
		return PlatformConnection{}, nil, fmt.Errorf("%s is missing, and its defaultRunsWorkloads is not known: say whether the "+
			"Platform's own cluster also runs workloads (--default-runs-workloads=true or false)", platformPath(cfg.ValuesDir))
	case errors.Is(err, errMissing):
		platform = PlatformConnection{
			Domain: cfg.Platform.Domain, PublicAddresses: cfg.Platform.PublicAddresses,
			DefaultRunsWorkloads: defaultRunsWorkloads,
			Storage:              dataCluster(cfg.Platform.Storage), NATS: dataCluster(cfg.Platform.NATS),
		}
		if err := platform.validate(); err != nil {
			return PlatformConnection{}, nil, err
		}
		return platform, &platform, nil
	case err != nil:
		return PlatformConnection{}, nil, err
	}
	if err := platform.matches(cfg.Platform, defaultRunsWorkloads); err != nil {
		return PlatformConnection{}, nil, fmt.Errorf("%s differs from what this run was given. "+
			"If the Platform changed, edit that file and run again, else fix the cluster config file:\n%w",
			platformPath(cfg.ValuesDir), err)
	}
	return platform, nil, nil
}
