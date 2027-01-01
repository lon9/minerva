package orchestrator

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Per-instance sidecar and per-Database headroom that the plan numbers do not
// cover (database-service-design.md ch.9).
const (
	// databaseExtraPods covers the short-lived initdb/join/backup Pods CNPG runs
	// next to the instances; without it a backup could be blocked by the quota.
	databaseExtraPods = 1
	// The barman plugin sidecar sets no resources, so the LimitRange defaults
	// (buildLimitRange) apply to it and count against the quota.
	databaseSidecarRequestCPU    = "50m"
	databaseSidecarRequestMemory = "64Mi"
	databaseSidecarLimitCPU      = "500m"
	databaseSidecarLimitMemory   = "512Mi"
)

// addDatabaseQuota adds, in place, what dbs need on top of the tenant base.
// Suspended Databases are counted in full: their PVCs stay, and a resume must
// not be refused by the quota.
func addDatabaseQuota(hard corev1.ResourceList, dbs []paasv1beta1.Database) {
	for i := range dbs {
		db := &dbs[i]
		plan, ok := databasePlans[db.Spec.Plan]
		if !ok {
			continue
		}
		n := databaseInstances(db)
		add(hard, corev1.ResourcePods, *resource.NewQuantity(n+databaseExtraPods, resource.DecimalSI))
		add(hard, corev1.ResourcePersistentVolumeClaims, *resource.NewQuantity(n, resource.DecimalSI))
		add(hard, corev1.ResourceRequestsStorage, *resource.NewQuantity(int64(db.Spec.StorageGB)*n<<30, resource.BinarySI))
		add(hard, corev1.ResourceRequestsCPU, scaled(plan.cpuRequest, databaseSidecarRequestCPU, n))
		add(hard, corev1.ResourceLimitsCPU, scaled(plan.cpuLimit, databaseSidecarLimitCPU, n))
		add(hard, corev1.ResourceRequestsMemory, scaled(plan.memory(), databaseSidecarRequestMemory, n))
		add(hard, corev1.ResourceLimitsMemory, scaled(plan.memory(), databaseSidecarLimitMemory, n))
	}
}

// scaled is n * (instance + sidecar).
func scaled(instance, sidecar string, n int64) resource.Quantity {
	q := resource.MustParse(instance)
	q.Add(resource.MustParse(sidecar))
	out := q.DeepCopy()
	for i := int64(1); i < n; i++ {
		out.Add(q)
	}
	return out
}

func add(hard corev1.ResourceList, name corev1.ResourceName, q resource.Quantity) {
	cur := hard[name]
	cur.Add(q)
	hard[name] = cur
}
