package workloadobs

import "github.com/lon9/minerva/pkg/rbac"

// Workload Observability's permission_keys (docs/design/workload-observability-design.md
// 4章). They are separate from application.* so that who may read logs, which can
// hold sensitive data, is decided apart from who may see an Application.
const (
	PermissionLogsRead    = "workloadobs.logs.read"
	PermissionMetricsRead = "workloadobs.metrics.read"
)

// ReadPermissionKeys are every key; the service only reads.
var ReadPermissionKeys = []string{PermissionLogsRead, PermissionMetricsRead}

// AllPermissionKeys lists every permission_key above, for cmd/iam-admin's
// seed-iam-permissions.
var AllPermissionKeys = append([]string{}, ReadPermissionKeys...)

// PermissionSpecs is the catalog declaration: both keys at tier=reader.
var PermissionSpecs = permissionSpecs(ReadPermissionKeys, rbac.TierReader)

func permissionSpecs(keys []string, tier rbac.Tier) []rbac.PermissionSpec {
	specs := make([]rbac.PermissionSpec, len(keys))
	for i, key := range keys {
		specs[i] = rbac.PermissionSpec{Key: key, Tier: tier}
	}
	return specs
}
