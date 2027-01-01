package database

import (
	"context"
	"fmt"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kubeclient"
)

// usage is what a Project's Databases add up to.
type usage struct {
	databases int
	storageGB int
	ha        int
}

// usageOf sums dbs, leaving out the one named except (the Database being changed).
func usageOf(dbs []paasv1beta1.Database, except string) usage {
	var u usage
	for i := range dbs {
		if dbs[i].Name == except {
			continue
		}
		u.databases++
		u.storageGB += int(dbs[i].Spec.StorageGB)
		if dbs[i].Spec.HighAvailability {
			u.ha++
		}
	}
	return u
}

// projectDatabases lists every Database of the Project on the cluster the request is routed
// to, across its Environments. Databases being deleted are included: they still hold their
// volumes until the Orchestrator's finalizer is done.
func (s *Service) projectDatabases(ctx context.Context, projectID string) ([]paasv1beta1.Database, error) {
	var list paasv1beta1.DatabaseList
	if err := s.client.List(ctx, &list, client.MatchingLabels{paasv1beta1.LabelProjectID: projectID}); err != nil {
		return nil, fmt.Errorf("database: list project databases: %w", err)
	}
	return list.Items, nil
}

// checkCreate refuses a new Database that would take the Project over any limit; others is what
// the Project already has.
func (l Limits) checkCreate(others usage, spec paasv1beta1.DatabaseSpec) error {
	if others.databases+1 > l.MaxDatabases {
		return limitExceeded("a project may have at most %d databases (%d in use)", l.MaxDatabases, others.databases)
	}
	if others.storageGB+int(spec.StorageGB) > l.MaxTotalStorageGB {
		return limitExceeded("a project may use at most %d GB of database storage in total (%d GB in use)", l.MaxTotalStorageGB, others.storageGB)
	}
	if spec.HighAvailability && others.ha+1 > l.MaxHighAvailability {
		return limitExceeded("a project may have at most %d highly available databases (%d in use)", l.MaxHighAvailability, others.ha)
	}
	return nil
}

// checkGrowth refuses a change that makes an existing Database take more than the Project's
// limits allow; others is what the Project's other Databases use. It only looks at the
// dimensions that grow, so any other change is allowed even over a lowered limit.
func (l Limits) checkGrowth(others usage, before, after paasv1beta1.DatabaseSpec) error {
	if after.StorageGB > before.StorageGB && others.storageGB+int(after.StorageGB) > l.MaxTotalStorageGB {
		return limitExceeded("a project may use at most %d GB of database storage in total (%d GB in use)",
			l.MaxTotalStorageGB, others.storageGB+int(before.StorageGB))
	}
	if after.HighAvailability && !before.HighAvailability && others.ha+1 > l.MaxHighAvailability {
		return limitExceeded("a project may have at most %d highly available databases (%d in use)", l.MaxHighAvailability, others.ha)
	}
	return nil
}

// ResourceLimit is one limit of a Project and how much of it is used.
type ResourceLimit struct {
	Resource string
	Limit    int
	Used     int
}

// GetLimits returns the Project's Database count and total storage limits with
// what its Databases add up to now.
func (s *Service) GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error) {
	if projectID == "" {
		return nil, invalidArgument("project_id must not be empty")
	}
	var u usage
	runs := true
	if s.projectCluster != nil {
		clusterID, err := s.projectCluster(ctx, projectID)
		if err != nil {
			return nil, fmt.Errorf("database: find the project's cluster: %w", err)
		}
		if runs = clusterID != ""; runs {
			ctx = kubeclient.WithCluster(ctx, clusterID)
		}
	}
	if runs {
		dbs, err := s.projectDatabases(ctx, projectID)
		if err != nil {
			return nil, err
		}
		u = usageOf(dbs, "")
	}
	return []ResourceLimit{
		{Resource: "databases", Limit: s.limits.MaxDatabases, Used: u.databases},
		{Resource: "database_storage_gb", Limit: s.limits.MaxTotalStorageGB, Used: u.storageGB},
	}, nil
}
