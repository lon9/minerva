package orchestrator

import (
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	// CNPG's status.phase is a sentence, not an identifier. These are the texts of 1.30.
	cnpgPhaseHealthy       = "Cluster in healthy state"
	cnpgPhaseUnrecoverable = "Cluster is unrecoverable and needs manual intervention"
	cnpgHibernationType    = "cnpg.io/hibernation"

	reasonDatabaseReady       = "Ready"
	reasonProvisioning        = "Provisioning"
	reasonUpdating            = "Updating"
	reasonResizing            = "Resizing"
	reasonStopping            = "Stopping"
	reasonStarting            = "Starting"
	reasonStopped             = "Stopped"
	reasonClusterUnrecovered  = "ClusterUnrecoverable"
	reasonBackupNotConfigured = "BackupNotConfigured"
	reasonDeleting            = "Deleting"
	reasonBackupStale         = "BackupStale"
	reasonBackupCurrent       = "BackupCurrent"

	// databaseBackupStaleAfter is how long a Database may go without a successful backup: a
	// daily schedule plus two hours of slack (ADR-0118 Decision 6).
	databaseBackupStaleAfter = 26 * time.Hour

	// databaseResizePoll is how often a Database waiting on a volume expansion is
	// looked at again: the PVC changes without raising a Cluster event.
	databaseResizePoll = 30 * time.Second
)

// databaseObservation is what the CNPG Cluster, its volumes and (once backups are configured)
// the Barman ObjectStore say about a Database.
type databaseObservation struct {
	Phase                 paasv1beta1.DatabasePhase
	Reason, Message       string
	ReadyInstances        int32
	LastSuccessfulBackup  *metav1.Time
	EarliestRecoveryPoint *metav1.Time
	// BackupHealth is nil when backups do not apply (not configured, or stopped).
	BackupHealth *backupHealth
	// Requeue is zero when nothing is pending.
	Requeue time.Duration
}

// backupHealth says whether the Database's backups are keeping up.
type backupHealth struct {
	Healthy         bool
	Reason, Message string
	// StaleIn is how long until a healthy Database goes stale; zero when it already is.
	StaleIn time.Duration
}

// observeBackupHealth judges the last successful backup against databaseBackupStaleAfter. A
// Database with no backup yet is measured from its creation, so it has a day to take its first.
func observeBackupHealth(db *paasv1beta1.Database, last *metav1.Time, now time.Time) *backupHealth {
	if db.Spec.Suspended {
		return nil
	}
	since, what := db.CreationTimestamp.Time, "the Database was created"
	if last != nil {
		since, what = last.Time, "the last successful backup"
	}
	age := now.Sub(since)
	if age > databaseBackupStaleAfter {
		return &backupHealth{
			Reason:  reasonBackupStale,
			Message: fmt.Sprintf("no successful backup for %s since %s", age.Truncate(time.Minute), what),
		}
	}
	return &backupHealth{Healthy: true, Reason: reasonBackupCurrent, StaleIn: databaseBackupStaleAfter - age}
}

// observeDatabase maps a CNPG Cluster's status onto a Database phase. cluster
// may be nil right after creation, before the cache has seen it.
//
// A hibernated Cluster still reports a healthy phase and Ready=True (spike D4),
// so the hibernation condition is read first. CNPG publishes no observed
// generation, so a spec change can show as healthy for a moment before the
// operator starts the rollout.
func observeDatabase(db *paasv1beta1.Database, cluster *unstructured.Unstructured, pvcs []corev1.PersistentVolumeClaim) databaseObservation {
	obs := databaseObservation{}
	var phase, phaseReason string
	var hibernated bool
	if cluster != nil {
		phase, _, _ = unstructured.NestedString(cluster.Object, "status", "phase")
		phaseReason, _, _ = unstructured.NestedString(cluster.Object, "status", "phaseReason")
		obs.ReadyInstances = int32(nestedCount(cluster, "status", "readyInstances"))
		hibernated = clusterCondition(cluster, cnpgHibernationType)
	}
	switch {
	case phase == cnpgPhaseUnrecoverable:
		obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseFailed, reasonClusterUnrecovered, phaseReason
	case db.Spec.Suspended && hibernated:
		obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseStopped, reasonStopped, "the database is stopped; its volumes are kept"
	case db.Spec.Suspended:
		obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseUpdating, reasonStopping, "waiting for the instances to hibernate"
	case hibernated:
		obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseUpdating, reasonStarting, "waiting for the instances to resume"
	case phase == cnpgPhaseHealthy && int64(obs.ReadyInstances) == databaseInstances(db):
		obs.Phase, obs.Reason = paasv1beta1.DatabasePhaseReady, reasonDatabaseReady
		if volumesStillGrowing(db, pvcs) {
			obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseUpdating, reasonResizing, "waiting for the volumes to grow to the requested size"
			obs.Requeue = databaseResizePoll
		}
	case db.Status.Phase == "" || db.Status.Phase == paasv1beta1.DatabasePhaseProvisioning:
		obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseProvisioning, reasonProvisioning, clusterProgress(phase, obs.ReadyInstances, db)
	default:
		obs.Phase, obs.Reason, obs.Message = paasv1beta1.DatabasePhaseUpdating, reasonUpdating, clusterProgress(phase, obs.ReadyInstances, db)
	}
	return obs
}

func clusterProgress(phase string, ready int32, db *paasv1beta1.Database) string {
	if phase == "" {
		phase = "waiting for the operator"
	}
	return fmt.Sprintf("%s (%d of %d instances ready)", phase, ready, databaseInstances(db))
}

// volumesStillGrowing reports a bound volume smaller than the requested size.
func volumesStillGrowing(db *paasv1beta1.Database, pvcs []corev1.PersistentVolumeClaim) bool {
	want := resource.MustParse(fmt.Sprintf("%dGi", db.Spec.StorageGB))
	for i := range pvcs {
		if have, ok := pvcs[i].Status.Capacity[corev1.ResourceStorage]; ok && have.Cmp(want) < 0 {
			return true
		}
	}
	return false
}

func databaseEndpoint(db *paasv1beta1.Database) *paasv1beta1.DatabaseEndpoint {
	return &paasv1beta1.DatabaseEndpoint{Host: db.Name + "-rw." + db.Namespace + ".svc", Port: postgresPort}
}

// clusterCondition reports whether the Cluster has a condition of the type with status True.
func clusterCondition(cluster *unstructured.Unstructured, condType string) bool {
	conds, _, _ := unstructured.NestedSlice(cluster.Object, "status", "conditions")
	for _, c := range conds {
		if m, ok := c.(map[string]any); ok && m["type"] == condType && strings.EqualFold(fmt.Sprint(m["status"]), "true") {
			return true
		}
	}
	return false
}

// nestedCount reads a count that the JSON decoder may hand back as int64 or float64.
func nestedCount(o *unstructured.Unstructured, fields ...string) int64 {
	v, found, _ := unstructured.NestedFieldNoCopy(o.Object, fields...)
	if !found {
		return 0
	}
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return 0
}

func nestedTime(o *unstructured.Unstructured, fields ...string) *metav1.Time {
	raw, found, _ := unstructured.NestedString(o.Object, fields...)
	if !found || raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil
	}
	mt := metav1.NewTime(t)
	return &mt
}
