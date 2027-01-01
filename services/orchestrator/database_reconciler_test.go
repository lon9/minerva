package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/databasetombstone"
)

const cnpgHealthy = "Cluster in healthy state"

type dbHarness struct {
	t   *testing.T
	c   client.Client
	cfg Config
	// now is the reconciler's clock; the zero value means the real one.
	now    time.Time
	events *captureEvents
}

func newDBHarness(t *testing.T, objs ...client.Object) *dbHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	for _, gvk := range []schema.GroupVersionKind{DatabaseClusterGVK, DatabaseScheduledBackupGVK, DatabaseObjectStoreGVK, DatabaseContentsGVK} {
		scheme.AddKnownTypeWithName(gvk, &unstructured.Unstructured{})
		list := gvk
		list.Kind += "List"
		scheme.AddKnownTypeWithName(list, &unstructured.UnstructuredList{})
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).
		WithStatusSubresource(&paasv1beta1.Database{}).Build()
	return &dbHarness{t: t, c: c, events: &captureEvents{}}
}

func (h *dbHarness) reconcile() reconcile.Result {
	h.t.Helper()
	r := &DatabaseReconciler{Client: h.c, Config: h.cfg, Notifications: h.events}
	if !h.now.IsZero() {
		r.Now = func() time.Time { return h.now }
	}
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: dbNamespace, Name: dbName})
	require.NoError(h.t, err)
	return res
}

func (h *dbHarness) database() *paasv1beta1.Database {
	h.t.Helper()
	var db paasv1beta1.Database
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, &db))
	return &db
}

func (h *dbHarness) cluster() *unstructured.Unstructured {
	h.t.Helper()
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(DatabaseClusterGVK)
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, c))
	return c
}

func (h *dbHarness) clusterExists() bool {
	h.t.Helper()
	c := &unstructured.Unstructured{}
	c.SetGroupVersionKind(DatabaseClusterGVK)
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, c)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(h.t, err)
	return true
}

// cnpgReports plays the CNPG operator: it writes the Cluster status.
func (h *dbHarness) cnpgReports(status map[string]any) {
	h.t.Helper()
	c := h.cluster()
	require.NoError(h.t, unstructured.SetNestedMap(c.Object, status, "status"))
	require.NoError(h.t, h.c.Update(context.Background(), c))
}

// pluginReports plays the Barman Cloud plugin: it records each server's recovery window on the
// ObjectStore. The CNPG Cluster's own status stays empty when the plugin takes the backups.
func (h *dbHarness) pluginReports(server string, first, lastSuccessful time.Time) {
	h.t.Helper()
	store := &unstructured.Unstructured{}
	store.SetGroupVersionKind(DatabaseObjectStoreGVK)
	key := types.NamespacedName{Namespace: dbNamespace, Name: backupConfig().DatabaseBackupObjectStore}
	require.NoError(h.t, h.c.Get(context.Background(), key, store))
	window := map[string]any{"serverRecoveryWindow": map[string]any{server: map[string]any{
		"firstRecoverabilityPoint": first.UTC().Format(time.RFC3339),
		"lastSuccessfulBackupTime": lastSuccessful.UTC().Format(time.RFC3339),
	}}}
	require.NoError(h.t, unstructured.SetNestedMap(store.Object, window, "status"))
	require.NoError(h.t, h.c.Update(context.Background(), store))
}

func healthy(ready int64) map[string]any {
	return map[string]any{"phase": cnpgHealthy, "readyInstances": ready, "instances": ready}
}

func hibernated() map[string]any {
	return map[string]any{
		"phase": cnpgHealthy, "readyInstances": int64(0),
		"conditions": []any{map[string]any{"type": "cnpg.io/hibernation", "status": "True"}},
	}
}

func (h *dbHarness) ready() metav1.Condition {
	h.t.Helper()
	for _, c := range h.database().Status.Conditions {
		if c.Type == paasv1beta1.ConditionDatabaseReady {
			return c
		}
	}
	h.t.Fatal("no Ready condition")
	return metav1.Condition{}
}

func (h *dbHarness) addPVC(capacity string) {
	h.t.Helper()
	pvc := &corev1.PersistentVolumeClaim{
		Name: dbName + "-1", Namespace: dbNamespace, Labels: map[string]string{labelCNPGCluster: dbName},
		Status: corev1.PersistentVolumeClaimStatus{Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(capacity)}},
	}
	require.NoError(h.t, h.c.Create(context.Background(), pvc))
}

func (h *dbHarness) update(mutate func(*paasv1beta1.Database)) {
	h.t.Helper()
	db := h.database()
	mutate(db)
	require.NoError(h.t, h.c.Update(context.Background(), db))
}

func TestDatabaseReconciler_createsTheClusterNetworkPolicyAndFinalizerOnFirstPass(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))

	// Act
	h.reconcile()

	// Assert
	db := h.database()
	require.Contains(t, db.Finalizers, paasv1beta1.DatabaseFinalizer)
	cluster := h.cluster()
	require.Len(t, cluster.GetOwnerReferences(), 1)
	require.Equal(t, db.UID, cluster.GetOwnerReferences()[0].UID)
	require.True(t, *cluster.GetOwnerReferences()[0].Controller)
	var policy networkingv1.NetworkPolicy
	require.NoError(t, h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName + "-cnpg"}, &policy))
	require.Len(t, policy.OwnerReferences, 1)
}

func TestDatabaseReconciler_reportsProvisioningWithTheEndpointUntilCNPGIsHealthy(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))

	// Act
	h.reconcile()

	// Assert
	db := h.database()
	require.Equal(t, paasv1beta1.DatabasePhaseProvisioning, db.Status.Phase)
	require.Equal(t, &paasv1beta1.DatabaseEndpoint{Host: dbName + "-rw." + dbNamespace + ".svc", Port: 5432}, db.Status.Endpoint)
	require.Equal(t, metav1.ConditionFalse, h.ready().Status)
	require.Equal(t, int64(1), db.Status.ObservedGeneration)
}

func TestDatabaseReconciler_becomesReadyWhenEveryInstanceIsReady(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))

	// Act
	res := h.reconcile()

	// Assert
	db := h.database()
	require.Equal(t, paasv1beta1.DatabasePhaseReady, db.Status.Phase)
	require.Equal(t, int32(1), db.Status.ReadyInstances)
	require.Equal(t, metav1.ConditionTrue, h.ready().Status)
	require.Zero(t, res.RequeueAfter)
}

func TestDatabaseReconciler_isNotReadyWhileAnInstanceIsMissing(t *testing.T) {
	// Arrange: HA wants three, CNPG reports a healthy cluster of one
	h := newDBHarness(t, testDatabase(func(d *paasv1beta1.Database) { d.Spec.HighAvailability = true }))
	h.reconcile()
	h.cnpgReports(healthy(1))

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseProvisioning, h.database().Status.Phase)
}

func TestDatabaseReconciler_aReadyDatabaseThatIsChangedReportsUpdating(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.reconcile()
	require.Equal(t, paasv1beta1.DatabasePhaseReady, h.database().Status.Phase)

	// Act: CNPG starts rolling the instance for the new plan
	h.update(func(d *paasv1beta1.Database) { d.Spec.Plan = paasv1beta1.DatabasePlanMedium })
	h.cnpgReports(map[string]any{"phase": "Upgrading cluster", "readyInstances": int64(0), "instances": int64(1)})
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseUpdating, h.database().Status.Phase)
	memory := nested(t, h.cluster(), unstructured.NestedString, "spec", "resources", "limits", "memory")
	require.Equal(t, "4Gi", memory)
}

func TestDatabaseReconciler_leavesTheClusterAloneWhenNothingChanged(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	before := h.cluster().GetResourceVersion()

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, before, h.cluster().GetResourceVersion())
}

func TestDatabaseReconciler_unrecoverableClusterIsFailed(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(map[string]any{"phase": "Cluster is unrecoverable and needs manual intervention", "phaseReason": "restore failed", "readyInstances": int64(0)})

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseFailed, h.database().Status.Phase)
	require.Equal(t, "ClusterUnrecoverable", h.ready().Reason)
	require.Contains(t, h.ready().Message, "restore failed")
}

func TestDatabaseReconciler_suspendHibernatesAndReportsStoppedOnceCNPGConfirms(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.reconcile()

	// Act: the user stops it, CNPG has not hibernated yet
	h.update(func(d *paasv1beta1.Database) { d.Spec.Suspended = true })
	h.reconcile()

	// Assert
	require.Equal(t, "on", h.cluster().GetAnnotations()[annotationCNPGHibernation])
	require.Equal(t, paasv1beta1.DatabasePhaseUpdating, h.database().Status.Phase)
	require.Equal(t, "Stopping", h.ready().Reason)

	// Act: CNPG hibernates. A hibernated cluster still reports a healthy phase (spike D4)
	h.cnpgReports(hibernated())
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseStopped, h.database().Status.Phase)
	require.Equal(t, "Stopped", h.ready().Reason)
}

func TestDatabaseReconciler_resumeIsUpdatingUntilTheInstancesAreBack(t *testing.T) {
	// Arrange: stopped
	h := newDBHarness(t, testDatabase(func(d *paasv1beta1.Database) { d.Spec.Suspended = true }))
	h.reconcile()
	h.cnpgReports(hibernated())
	h.reconcile()
	require.Equal(t, paasv1beta1.DatabasePhaseStopped, h.database().Status.Phase)

	// Act: start it; the hibernation condition has not cleared yet
	h.update(func(d *paasv1beta1.Database) { d.Spec.Suspended = false })
	h.reconcile()

	// Assert
	require.Equal(t, "off", h.cluster().GetAnnotations()[annotationCNPGHibernation])
	require.Equal(t, paasv1beta1.DatabasePhaseUpdating, h.database().Status.Phase)
	require.Equal(t, "Starting", h.ready().Reason)

	// Act: instances are back
	h.cnpgReports(healthy(1))
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseReady, h.database().Status.Phase)
}

func TestDatabaseReconciler_reportsResizingWhileAVolumeIsSmallerThanRequested(t *testing.T) {
	// Arrange: 20Gi asked, the PVC still shows 10Gi
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.addPVC("10Gi")

	// Act
	res := h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseUpdating, h.database().Status.Phase)
	require.Equal(t, "Resizing", h.ready().Reason)
	require.Positive(t, res.RequeueAfter, "a PVC resize raises no Cluster event, so the reconciler polls")
}

func TestDatabaseReconciler_isReadyOnceTheVolumeHasGrown(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.addPVC("20Gi")

	// Act
	h.reconcile()

	// Assert
	require.Equal(t, paasv1beta1.DatabasePhaseReady, h.database().Status.Phase)
}

func TestDatabaseReconciler_copiesBackupTimesFromTheObjectStoreRecoveryWindow(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.cfg = backupConfig()
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.pluginReports(dbName, time.Date(2026, 10, 10, 3, 10, 0, 0, time.UTC), time.Date(2026, 10, 17, 3, 10, 0, 0, time.UTC))

	// Act
	h.reconcile()

	// Assert
	db := h.database()
	require.True(t, time.Date(2026, 10, 17, 3, 10, 0, 0, time.UTC).Equal(db.Status.LastSuccessfulBackup.Time))
	require.True(t, time.Date(2026, 10, 10, 3, 10, 0, 0, time.UTC).Equal(db.Status.EarliestRecoveryPoint.Time))
}

func TestDatabaseReconciler_ignoresTheRecoveryWindowOfAnotherServer(t *testing.T) {
	// Arrange: the Namespace's ObjectStore also holds a sibling Database's window
	h := newDBHarness(t, testDatabase(nil))
	h.cfg = backupConfig()
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.pluginReports("db-someoneelse", time.Date(2026, 10, 10, 3, 10, 0, 0, time.UTC), time.Date(2026, 10, 17, 3, 10, 0, 0, time.UTC))

	// Act
	h.reconcile()

	// Assert
	db := h.database()
	require.Nil(t, db.Status.LastSuccessfulBackup)
	require.Nil(t, db.Status.EarliestRecoveryPoint)
}

func TestDatabasesInNamespace_wakesEveryDatabaseOfTheObjectStoresNamespace(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil), &paasv1beta1.Database{Name: "db-other", Namespace: "env-elsewhere"})
	r := &DatabaseReconciler{Client: h.c}
	store := &unstructured.Unstructured{}
	store.SetNamespace(dbNamespace)

	// Act
	reqs := r.databasesInNamespace(context.Background(), store)

	// Assert
	require.Equal(t, []reconcile.Request{{Namespace: dbNamespace, Name: dbName}}, reqs)
}

func TestDatabaseReconciler_noScheduledBackupWithoutAnObjectStore(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))

	// Act
	h.reconcile()

	// Assert
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(DatabaseScheduledBackupGVK)
	require.NoError(t, h.c.List(context.Background(), &list))
	require.Empty(t, list.Items)
}

func TestDatabaseReconciler_withAnObjectStoreSchedulesBackupsAndPausesThemWhileStopped(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.cfg.DatabaseBackupObjectStore = "database-backups"
	h.reconcile()
	backup := func() *unstructured.Unstructured {
		b := &unstructured.Unstructured{}
		b.SetGroupVersionKind(DatabaseScheduledBackupGVK)
		require.NoError(t, h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, b))
		return b
	}
	require.Len(t, backup().GetOwnerReferences(), 1)
	require.False(t, nested(t, backup(), unstructured.NestedBool, "spec", "suspend"))

	// Act
	h.update(func(d *paasv1beta1.Database) { d.Spec.Suspended = true })
	h.reconcile()

	// Assert
	require.True(t, nested(t, backup(), unstructured.NestedBool, "spec", "suspend"))
}

func (h *dbHarness) objectStores() []unstructured.Unstructured {
	h.t.Helper()
	var list unstructured.UnstructuredList
	list.SetGroupVersionKind(DatabaseObjectStoreGVK)
	require.NoError(h.t, h.c.List(context.Background(), &list))
	return list.Items
}

func TestDatabaseReconciler_createsTheObjectStoreBeforeTheClusterThatArchivesToIt(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.cfg = backupConfig()

	// Act
	h.reconcile()
	h.reconcile()

	// Assert
	stores := h.objectStores()
	require.Len(t, stores, 1)
	require.Equal(t, "database-backups", stores[0].GetName())
	require.Empty(t, stores[0].GetOwnerReferences(), "the store is shared by the Namespace's Databases, so no single Database owns it")
}

func TestDatabaseReconciler_noObjectStoreWithoutBackupConfiguration(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))

	// Act
	h.reconcile()

	// Assert
	require.Empty(t, h.objectStores())
}

func TestDatabaseReconciler_restoreWithoutBackupsConfiguredFailsWithoutCreatingACluster(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(func(d *paasv1beta1.Database) {
		d.Spec.RestoreFrom = &paasv1beta1.DatabaseRestoreSource{DatabaseID: "db-source0001"}
	}))

	// Act
	h.reconcile()

	// Assert
	require.False(t, h.clusterExists())
	require.Equal(t, paasv1beta1.DatabasePhaseFailed, h.database().Status.Phase)
	require.Equal(t, "BackupNotConfigured", h.ready().Reason)
}

func TestDatabaseReconciler_deletionRemovesTheClusterAndWaitsForItsVolumes(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.addPVC("20Gi")
	require.NoError(t, h.c.Delete(context.Background(), h.database()))

	// Act: first pass deletes the Cluster
	h.reconcile()

	// Assert
	require.False(t, h.clusterExists())
	db := h.database()
	require.Equal(t, paasv1beta1.DatabasePhaseDeleting, db.Status.Phase)
	require.Contains(t, db.Finalizers, paasv1beta1.DatabaseFinalizer, "the volume is still there")

	// Act: the volume is garbage-collected
	require.NoError(t, h.c.Delete(context.Background(), &corev1.PersistentVolumeClaim{Name: dbName + "-1", Namespace: dbNamespace}))
	h.reconcile()

	// Assert: the Database itself is gone
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, &paasv1beta1.Database{})
	require.True(t, apierrors.IsNotFound(err))
}

// deleteBackedUpDatabase reconciles a Database whose backups reach back to earliest, then deletes
// it and runs the pass that removes its Cluster.
func (h *dbHarness) deleteBackedUpDatabase(earliest *metav1.Time) {
	h.t.Helper()
	h.reconcile()
	h.cnpgReports(healthy(1))
	h.addPVC("20Gi")
	db := h.database()
	db.Status.EarliestRecoveryPoint = earliest
	require.NoError(h.t, h.c.Status().Update(context.Background(), db))
	require.NoError(h.t, h.c.Delete(context.Background(), h.database()))
	h.reconcile()
}

// volumeCollected plays garbage collection removing the volume, then runs the finishing pass.
func (h *dbHarness) volumeCollected() {
	h.t.Helper()
	require.NoError(h.t, h.c.Delete(context.Background(), &corev1.PersistentVolumeClaim{Name: dbName + "-1", Namespace: dbNamespace}))
	h.reconcile()
}

func (h *dbHarness) tombstone() (*corev1.ConfigMap, bool) {
	h.t.Helper()
	var cm corev1.ConfigMap
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: databasetombstone.Name(dbName)}, &cm)
	if apierrors.IsNotFound(err) {
		return nil, false
	}
	require.NoError(h.t, err)
	return &cm, true
}

func TestDatabaseReconciler_deletionLeavesATombstoneForARestoreWithinTheGracePeriod(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))
	h.now = backupClock
	earliest := metav1.NewTime(backupClock.Add(-3 * 24 * time.Hour))

	// Act
	h.deleteBackedUpDatabase(&earliest)
	h.volumeCollected()

	// Assert
	cm, ok := h.tombstone()
	require.True(t, ok, "the Database object is gone, so the restore check needs the tombstone")
	info, err := databasetombstone.Parse(cm)
	require.NoError(t, err)
	require.Equal(t, dbName, info.DatabaseID)
	require.True(t, earliest.Time.Equal(info.EarliestRecoveryPoint))
	require.True(t, backupClock.Equal(info.DeletedAt))
	require.Empty(t, cm.OwnerReferences, "the tombstone has to outlive the Database it describes")
}

func TestDatabaseReconciler_aDeletingDatabaseKeepsItsRecoveryWindow(t *testing.T) {
	// Arrange: a restore after a mistaken delete reads the window from the deleting Database
	h := newDBHarness(t, testDatabase(nil))
	earliest := metav1.NewTime(backupClock.Add(-3 * 24 * time.Hour))

	// Act
	h.deleteBackedUpDatabase(&earliest)

	// Assert
	got := h.database().Status.EarliestRecoveryPoint
	require.NotNil(t, got)
	require.True(t, earliest.Time.Equal(got.Time))
}

func TestDatabaseReconciler_deletionOfADatabaseThatNeverBackedUpLeavesNoTombstone(t *testing.T) {
	// Arrange
	h := newDBHarness(t, testDatabase(nil))

	// Act
	h.deleteBackedUpDatabase(nil)
	h.volumeCollected()

	// Assert
	_, ok := h.tombstone()
	require.False(t, ok)
}

func TestDatabaseReconciler_deletionOfADatabaseMarkedSkipTombstoneLeavesNoTombstone(t *testing.T) {
	// Arrange: Project deletion has no grace period, even for a Database with backups
	h := newDBHarness(t, testDatabase(nil))
	h.now = backupClock
	earliest := metav1.NewTime(backupClock.Add(-3 * 24 * time.Hour))
	h.reconcile()
	db := h.database()
	db.Annotations = map[string]string{paasv1beta1.AnnotationSkipTombstone: "true"}
	require.NoError(t, h.c.Update(context.Background(), db))

	// Act
	h.deleteBackedUpDatabase(&earliest)
	h.volumeCollected()

	// Assert
	_, ok := h.tombstone()
	require.False(t, ok)
}

func TestDatabaseReconciler_anExistingTombstoneKeepsItsEarlierDeleteTime(t *testing.T) {
	// Arrange: an earlier pass already wrote the tombstone before the delete could finish
	h := newDBHarness(t, testDatabase(nil))
	h.now = backupClock
	earliest := metav1.NewTime(backupClock.Add(-3 * 24 * time.Hour))
	h.deleteBackedUpDatabase(&earliest)
	stale, _ := databasetombstone.New(h.database(), backupClock.Add(-time.Hour))
	require.NoError(t, h.c.Create(context.Background(), stale))

	// Act
	h.volumeCollected()

	// Assert: the week does not restart
	cm, ok := h.tombstone()
	require.True(t, ok)
	info, err := databasetombstone.Parse(cm)
	require.NoError(t, err)
	require.True(t, backupClock.Add(-time.Hour).Equal(info.DeletedAt))
}

func TestDatabaseReconciler_aMissingDatabaseIsNotAnError(t *testing.T) {
	// Arrange
	h := newDBHarness(t)

	// Act / Assert
	require.NotPanics(t, func() { h.reconcile() })
}

var backupClock = time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

// backedUpDatabase is a Database created createdAgo before backupClock.
func backedUpDatabase(createdAgo time.Duration) *paasv1beta1.Database {
	return testDatabase(func(d *paasv1beta1.Database) {
		d.CreationTimestamp = metav1.NewTime(backupClock.Add(-createdAgo))
	})
}

func (h *dbHarness) backupHealthy() *metav1.Condition {
	h.t.Helper()
	for _, c := range h.database().Status.Conditions {
		if c.Type == paasv1beta1.ConditionDatabaseBackupHealthy {
			return &c
		}
	}
	return nil
}

func (h *dbHarness) lastBackupWas(ago time.Duration) {
	h.t.Helper()
	h.cnpgReports(healthy(1))
	h.pluginReports(dbName, backupClock.Add(-ago-time.Hour), backupClock.Add(-ago))
}

func TestDatabaseReconciler_flagsABackupOlderThan26Hours(t *testing.T) {
	// Arrange
	h := newDBHarness(t, backedUpDatabase(10*24*time.Hour))
	h.cfg, h.now = backupConfig(), backupClock
	h.reconcile()
	h.lastBackupWas(27 * time.Hour)

	// Act
	h.reconcile()

	// Assert
	cond := h.backupHealthy()
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "BackupStale", cond.Reason)
}

func TestDatabaseReconciler_flagsADatabaseThatNeverGotItsFirstBackup(t *testing.T) {
	// Arrange: nothing succeeded since creation, well past 26 hours
	h := newDBHarness(t, backedUpDatabase(30*time.Hour))
	h.cfg, h.now = backupConfig(), backupClock

	// Act
	h.reconcile()

	// Assert
	cond := h.backupHealthy()
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
}

func TestDatabaseReconciler_aRecentBackupIsHealthyAndTheReconcilerWakesWhenItWouldGoStale(t *testing.T) {
	// Arrange
	h := newDBHarness(t, backedUpDatabase(10*24*time.Hour))
	h.cfg, h.now = backupConfig(), backupClock
	h.reconcile()
	h.lastBackupWas(2 * time.Hour)

	// Act
	res := h.reconcile()

	// Assert
	cond := h.backupHealthy()
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
	require.Greater(t, res.RequeueAfter, 23*time.Hour, "26h after the backup, which was 2h ago")
	require.LessOrEqual(t, res.RequeueAfter, 25*time.Hour)
}

func TestDatabaseReconciler_aNewDatabaseHasUntilItsFirstBackupIsDue(t *testing.T) {
	// Arrange
	h := newDBHarness(t, backedUpDatabase(time.Hour))
	h.cfg, h.now = backupConfig(), backupClock

	// Act
	h.reconcile()

	// Assert
	cond := h.backupHealthy()
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionTrue, cond.Status)
}

func TestDatabaseReconciler_noBackupConditionWithoutBackupsOrWhileStopped(t *testing.T) {
	// Arrange
	notConfigured := newDBHarness(t, backedUpDatabase(30*time.Hour))
	notConfigured.now = backupClock
	stopped := newDBHarness(t, testDatabase(func(d *paasv1beta1.Database) {
		d.CreationTimestamp = metav1.NewTime(backupClock.Add(-30 * time.Hour))
		d.Spec.Suspended = true
	}))
	stopped.cfg, stopped.now = backupConfig(), backupClock

	// Act
	notConfigured.reconcile()
	stopped.reconcile()

	// Assert
	require.Nil(t, notConfigured.backupHealthy())
	require.Nil(t, stopped.backupHealthy(), "a hibernated cluster takes no backups")
}

func TestDatabaseReconciler_deletionInATerminatingNamespaceFinishesWithoutATombstone(t *testing.T) {
	// Arrange: the Namespace is being deleted (Project deletion), so a tombstone cannot be
	// created in it and would be removed with it anyway; the finalizer must still come off.
	now := metav1.Now()
	ns := &corev1.Namespace{Name: dbNamespace, DeletionTimestamp: &now, Finalizers: []string{"kubernetes"}}
	h := newDBHarness(t, testDatabase(nil), ns)
	h.now = backupClock
	earliest := metav1.NewTime(backupClock.Add(-3 * 24 * time.Hour))

	// Act
	h.deleteBackedUpDatabase(&earliest)
	h.volumeCollected()

	// Assert
	_, ok := h.tombstone()
	require.False(t, ok)
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: dbNamespace, Name: dbName}, &paasv1beta1.Database{})
	require.True(t, apierrors.IsNotFound(err), "the finalizer came off")
}

func TestDatabaseReconciler_labelsTheObjectStoreWithItsProjectForTheCredentialsReconciler(t *testing.T) {
	h := newDBHarness(t, testDatabase(nil))
	h.cfg.DatabaseBackupObjectStore = "database-backups"

	h.reconcile()

	stores := h.objectStores()
	require.Len(t, stores, 1)
	require.Equal(t, "p1", stores[0].GetLabels()[paasv1beta1.LabelProjectID])
}

func TestDatabaseReconciler_addsTheProjectLabelToAnObjectStoreCreatedWithoutIt(t *testing.T) {
	h := newDBHarness(t, testDatabase(nil))
	h.cfg.DatabaseBackupObjectStore = "database-backups"
	h.reconcile()
	store := &unstructured.Unstructured{}
	store.SetGroupVersionKind(DatabaseObjectStoreGVK)
	key := types.NamespacedName{Namespace: dbNamespace, Name: "database-backups"}
	require.NoError(t, h.c.Get(context.Background(), key, store))
	// What an ObjectStore written before the label looks like: no label, and the hash of the spec alone.
	store.SetLabels(nil)
	store.SetAnnotations(map[string]string{annotationDesiredHash: desiredHash(store.Object["spec"])})
	require.NoError(t, h.c.Update(context.Background(), store))

	h.reconcile()

	require.NoError(t, h.c.Get(context.Background(), key, store))
	require.Equal(t, "p1", store.GetLabels()[paasv1beta1.LabelProjectID])
}
