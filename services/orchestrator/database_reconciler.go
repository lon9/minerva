package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/databasetombstone"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

// databaseDeletePoll is how often a deleting Database re-checks that its
// volumes are gone; their removal is garbage collection, not a watched event.
const databaseDeletePoll = 5 * time.Second

// DatabaseReconciler turns a Database into a CloudNativePG Cluster, the
// NetworkPolicy the CNPG machinery needs, CNPG's Database for the extensions, and (once backups are configured) a
// ScheduledBackup, then maps the Cluster's progress back onto Database.status
// (database-service-design.md ch.3-4, ADR-0116).
type DatabaseReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	Config Config
	// Notifications receives the project-scoped events of database_notify.go; nil discards them.
	Notifications platformevents.Recorder
	// Now is injectable for tests; nil means time.Now.
	Now func() time.Time
}

func (r *DatabaseReconciler) notifier() platformevents.Recorder {
	if r.Notifications != nil {
		return r.Notifications
	}
	return platformevents.Discard
}

func (r *DatabaseReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Reconcile drives one Database to the state its spec describes.
func (r *DatabaseReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var db paasv1beta1.Database
	if err := r.Get(ctx, req.NamespacedName, &db); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !db.DeletionTimestamp.IsZero() {
		requeue, err := r.finalize(ctx, &db)
		return ctrl.Result{RequeueAfter: requeue}, err
	}
	if controllerutil.AddFinalizer(&db, paasv1beta1.DatabaseFinalizer) {
		if err := r.Update(ctx, &db); err != nil {
			return ctrl.Result{}, err
		}
	}
	requeue, err := r.reconcileDatabase(ctx, &db)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return ctrl.Result{RequeueAfter: requeue}, err
}

func (r *DatabaseReconciler) reconcileDatabase(ctx context.Context, db *paasv1beta1.Database) (time.Duration, error) {
	desired, err := buildCluster(db, r.Config)
	if errors.Is(err, errBackupNotConfigured) {
		return 0, r.setStatus(ctx, db, databaseObservation{
			Phase: paasv1beta1.DatabasePhaseFailed, Reason: reasonBackupNotConfigured, Message: err.Error(),
		})
	}
	if err != nil {
		return 0, err
	}
	if err := r.ensurePolicy(ctx, db); err != nil {
		return 0, err
	}
	if r.Config.DatabaseBackupObjectStore != "" {
		// The Cluster's plugin and a restore both name the store, so it comes first.
		if err := r.ensureObjectStore(ctx, db); err != nil {
			return 0, err
		}
	}
	if err := r.ensureCluster(ctx, db, desired); err != nil {
		return 0, err
	}
	if r.Config.DatabaseBackupObjectStore != "" {
		if err := r.ensureScheduledBackup(ctx, db); err != nil {
			return 0, err
		}
	}
	contents, err := r.ensureExtensions(ctx, db)
	if err != nil {
		return 0, err
	}
	cluster, err := r.getCluster(ctx, db)
	if err != nil {
		return 0, err
	}
	pvcs, err := r.clusterVolumes(ctx, db)
	if err != nil {
		return 0, err
	}
	obs := withExtensions(db, contents, observeDatabase(db, cluster, pvcs))
	if r.Config.DatabaseBackupObjectStore != "" {
		window, err := r.recoveryWindow(ctx, db)
		if err != nil {
			return 0, err
		}
		obs.LastSuccessfulBackup, obs.EarliestRecoveryPoint = window.lastSuccessful, window.first
		obs.BackupHealth = observeBackupHealth(db, obs.LastSuccessfulBackup, r.now())
		if h := obs.BackupHealth; h != nil && h.Healthy {
			// Nothing about a missing backup raises an event, so wake up when it turns stale.
			obs.Requeue = soonest(obs.Requeue, h.StaleIn+time.Minute)
		}
	}
	return obs.Requeue, r.setStatus(ctx, db, obs)
}

func (r *DatabaseReconciler) ensurePolicy(ctx context.Context, db *paasv1beta1.Database) error {
	desired := buildDatabaseNetworkPolicy(db, r.Config)
	if err := controllerutil.SetControllerReference(db, desired, r.Scheme()); err != nil {
		return err
	}
	return ensureObject(ctx, r.Client, desired, desiredHash(desired.Spec), func(existing, want client.Object) {
		e, w := existing.(*networkingv1.NetworkPolicy), want.(*networkingv1.NetworkPolicy)
		e.Spec = w.Spec
		e.Labels = mergeLabels(e.Labels, w.Labels)
	})
}

// ensureCluster writes the Cluster only when its desired state changed: CNPG
// rolls the instances on a spec change, so an idempotent rewrite is not free.
func (r *DatabaseReconciler) ensureCluster(ctx context.Context, db *paasv1beta1.Database, desired *unstructured.Unstructured) error {
	if err := controllerutil.SetControllerReference(db, desired, r.Scheme()); err != nil {
		return err
	}
	hash := desiredHash([]any{desired.Object["spec"], desired.GetAnnotations()})
	return ensureObject(ctx, r.Client, desired, hash, func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		e.SetLabels(mergeLabels(e.GetLabels(), w.GetLabels()))
		e.SetAnnotations(mergeLabels(e.GetAnnotations(), w.GetAnnotations()))
	})
}

// ensureObjectStore writes the Namespace's shared ObjectStore. It has no owner: no one Database
// may take it down, and it goes with the Namespace.
func (r *DatabaseReconciler) ensureObjectStore(ctx context.Context, db *paasv1beta1.Database) error {
	desired := buildObjectStore(db, r.Config)
	return ensureObject(ctx, r.Client, desired, desiredHash([]any{desired.Object["spec"], desired.GetLabels()}), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
		e.SetLabels(mergeLabels(e.GetLabels(), w.GetLabels()))
	})
}

func (r *DatabaseReconciler) ensureScheduledBackup(ctx context.Context, db *paasv1beta1.Database) error {
	desired := buildScheduledBackup(db)
	if err := controllerutil.SetControllerReference(db, desired, r.Scheme()); err != nil {
		return err
	}
	return ensureObject(ctx, r.Client, desired, desiredHash(desired.Object["spec"]), func(existing, want client.Object) {
		e, w := existing.(*unstructured.Unstructured), want.(*unstructured.Unstructured)
		e.Object["spec"] = w.Object["spec"]
	})
}

// recoveryWindow is what the Barman plugin reports for this Database's server. The plugin takes
// the backups, so the CNPG Cluster's own lastSuccessfulBackup/firstRecoverabilityPoint stay empty
// (checked on the dev cluster); it records the window on the ObjectStore, keyed by serverName,
// which is the Database id.
type recoveryWindow struct{ first, lastSuccessful *metav1.Time }

func (r *DatabaseReconciler) recoveryWindow(ctx context.Context, db *paasv1beta1.Database) (recoveryWindow, error) {
	store := &unstructured.Unstructured{}
	store.SetGroupVersionKind(DatabaseObjectStoreGVK)
	err := r.Get(ctx, client.ObjectKey{Namespace: db.Namespace, Name: r.Config.DatabaseBackupObjectStore}, store)
	if apierrors.IsNotFound(err) {
		return recoveryWindow{}, nil
	}
	if err != nil {
		return recoveryWindow{}, fmt.Errorf("get ObjectStore: %w", err)
	}
	return recoveryWindow{
		first:          nestedTime(store, "status", "serverRecoveryWindow", db.Name, "firstRecoverabilityPoint"),
		lastSuccessful: nestedTime(store, "status", "serverRecoveryWindow", db.Name, "lastSuccessfulBackupTime"),
	}, nil
}

// databasesInNamespace wakes every Database of the ObjectStore's Namespace: the ObjectStore is
// shared, and the plugin records a finished backup on it without raising a Cluster event.
func (r *DatabaseReconciler) databasesInNamespace(ctx context.Context, obj client.Object) []reconcile.Request {
	var list paasv1beta1.DatabaseList
	if err := r.List(ctx, &list, client.InNamespace(obj.GetNamespace())); err != nil {
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return reqs
}

func (r *DatabaseReconciler) getCluster(ctx context.Context, db *paasv1beta1.Database) (*unstructured.Unstructured, error) {
	cluster := &unstructured.Unstructured{}
	cluster.SetGroupVersionKind(DatabaseClusterGVK)
	err := r.Get(ctx, client.ObjectKeyFromObject(db), cluster)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	return cluster, err
}

func (r *DatabaseReconciler) clusterVolumes(ctx context.Context, db *paasv1beta1.Database) ([]corev1.PersistentVolumeClaim, error) {
	var pvcs corev1.PersistentVolumeClaimList
	if err := r.List(ctx, &pvcs, client.InNamespace(db.Namespace), client.MatchingLabels{labelCNPGCluster: db.Name}); err != nil {
		return nil, err
	}
	return pvcs.Items, nil
}

// finalize deletes the Cluster and holds the Database until its volumes are
// gone, so a Database recreated under the same name never meets the old data.
func (r *DatabaseReconciler) finalize(ctx context.Context, db *paasv1beta1.Database) (time.Duration, error) {
	if !controllerutil.ContainsFinalizer(db, paasv1beta1.DatabaseFinalizer) {
		return 0, nil
	}
	cluster, err := r.getCluster(ctx, db)
	if err != nil {
		return 0, err
	}
	if cluster != nil && cluster.GetDeletionTimestamp().IsZero() {
		if err := r.Delete(ctx, cluster); client.IgnoreNotFound(err) != nil {
			return 0, err
		}
	}
	pvcs, err := r.clusterVolumes(ctx, db)
	if err != nil {
		return 0, err
	}
	if cluster != nil || len(pvcs) > 0 {
		// The recovery window is carried over: a restore after a mistaken delete reads it from
		// the Database while it is deleting, and from the tombstone once it is gone.
		return databaseDeletePoll, r.setStatus(ctx, db, databaseObservation{
			Phase: paasv1beta1.DatabasePhaseDeleting, Reason: reasonDeleting, Message: "waiting for the instances and volumes to be removed",
			LastSuccessfulBackup: db.Status.LastSuccessfulBackup, EarliestRecoveryPoint: db.Status.EarliestRecoveryPoint,
		})
	}
	if err := r.leaveTombstone(ctx, db); err != nil {
		return 0, err
	}
	controllerutil.RemoveFinalizer(db, paasv1beta1.DatabaseFinalizer)
	return 0, client.IgnoreNotFound(r.Update(ctx, db))
}

// leaveTombstone records what a restore of the deleted Database needs, for the grace period
// (ADR-0118). An existing tombstone is kept as it is, so a pass repeated after a failed
// finalizer update does not restart the week. A Database that never completed a backup has
// nothing to restore from and leaves none, and so does one marked AnnotationSkipTombstone
// (Project deletion has no grace period).
func (r *DatabaseReconciler) leaveTombstone(ctx context.Context, db *paasv1beta1.Database) error {
	if db.Annotations[paasv1beta1.AnnotationSkipTombstone] == "true" {
		return nil
	}
	cm, ok := databasetombstone.New(db, r.now())
	if !ok {
		return nil
	}
	// A Namespace being deleted refuses new objects, and a tombstone in it would go with it.
	// Without this the finalizer never comes off and the Namespace stays Terminating.
	var ns corev1.Namespace
	if err := r.Get(ctx, types.NamespacedName{Name: db.Namespace}, &ns); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("database: look up namespace %s: %w", db.Namespace, err)
	} else if err == nil && !ns.DeletionTimestamp.IsZero() {
		return nil
	}
	if err := r.Create(ctx, cm); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("database: leave tombstone for %s: %w", db.Name, err)
	}
	return nil
}

// setStatus records the observation, skipping the write when nothing changed.
func (r *DatabaseReconciler) setStatus(ctx context.Context, db *paasv1beta1.Database, obs databaseObservation) error {
	updated := db.DeepCopy()
	updated.Status.ObservedGeneration = db.Generation
	updated.Status.Phase = obs.Phase
	updated.Status.Endpoint = databaseEndpoint(db)
	updated.Status.ReadyInstances = obs.ReadyInstances
	updated.Status.LastSuccessfulBackup = obs.LastSuccessfulBackup
	updated.Status.EarliestRecoveryPoint = obs.EarliestRecoveryPoint
	ready := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.DatabasePhaseReady {
		ready = metav1.ConditionTrue
	}
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionDatabaseReady, Status: ready, Reason: obs.Reason, Message: obs.Message, ObservedGeneration: db.Generation,
	}, r.now())
	r.setBackupCondition(&updated.Status, obs, db.Generation)
	if equality.Semantic.DeepEqual(db.Status, updated.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		return err
	}
	// Judged against the status before this write, so each transition is reported once.
	r.notify(ctx, db, db.Status, obs)
	db.Status = updated.Status
	db.ResourceVersion = updated.ResourceVersion
	return nil
}

// setBackupCondition records the BackupHealthy condition, or drops it when backups do not apply.
func (r *DatabaseReconciler) setBackupCondition(status *paasv1beta1.DatabaseStatus, obs databaseObservation, generation int64) {
	h := obs.BackupHealth
	if h == nil {
		apimeta.RemoveStatusCondition(&status.Conditions, paasv1beta1.ConditionDatabaseBackupHealthy)
		return
	}
	state := metav1.ConditionFalse
	if h.Healthy {
		state = metav1.ConditionTrue
	}
	upsertCondition(&status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionDatabaseBackupHealthy, Status: state, Reason: h.Reason, Message: h.Message, ObservedGeneration: generation,
	}, r.now())
}

// soonest is the shorter of two requeue delays, where zero means none.
func soonest(a, b time.Duration) time.Duration {
	if a == 0 || (b != 0 && b < a) {
		return b
	}
	return a
}

// SetupWithManager registers the reconciler for Database objects, waking it
// for the Cluster and NetworkPolicy it owns. It must only be called when the
// CNPG CRDs exist (DatabaseEnabled).
func (r *DatabaseReconciler) SetupWithManager(mgr ctrl.Manager) error {
	cluster := &unstructured.Unstructured{}
	cluster.SetGroupVersionKind(DatabaseClusterGVK)
	contents := &unstructured.Unstructured{}
	contents.SetGroupVersionKind(DatabaseContentsGVK)
	b := ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Database{}).
		Owns(cluster).
		Owns(contents).
		Owns(&networkingv1.NetworkPolicy{})
	if r.Config.DatabaseBackupObjectStore != "" {
		// The Barman CRDs exist only where backups are configured.
		store := &unstructured.Unstructured{}
		store.SetGroupVersionKind(DatabaseObjectStoreGVK)
		b = b.Watches(store, handler.EnqueueRequestsFromMapFunc(r.databasesInNamespace))
	}
	return b.WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
