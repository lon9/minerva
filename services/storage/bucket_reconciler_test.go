package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/services/storage"
)

const testUID = types.UID("1234-uid")

type fakeBackend struct {
	ensured, versioned, deleted   []string
	ensureErr, versionErr, delErr error
	pingErr                       error
}

func (f *fakeBackend) Ping(context.Context) error { return f.pingErr }

func (f *fakeBackend) EnsureBucket(_ context.Context, name string) error {
	f.ensured = append(f.ensured, name)
	return f.ensureErr
}

func (f *fakeBackend) EnableVersioning(_ context.Context, name string) error {
	f.versioned = append(f.versioned, name)
	return f.versionErr
}

func (f *fakeBackend) DeleteBucket(_ context.Context, name string) error {
	f.deleted = append(f.deleted, name)
	return f.delErr
}

// staticCells resolves every cell name to the same client (single-fake tests).
type staticCells struct{ c storage.CellClient }

func (s staticCells) Get(context.Context, string) (storage.CellClient, error) { return s.c, nil }

func cellsOf(b storage.BucketBackend) storage.CellResolver {
	return staticCells{storage.CellClient{Backend: b}}
}

var reconcileNow = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

func liveBucket() *paasv1beta1.Bucket {
	b := existingBucket("assets", testProject)
	b.UID = testUID
	b.Finalizers = []string{paasv1beta1.BucketFinalizer}
	return b
}

func reconcileBucket(t *testing.T, c client.Client, backend *fakeBackend, opts ...func(*storage.BucketReconciler)) (reconcile.Result, error) {
	t.Helper()
	seedDefaultCell(t, c)
	r := &storage.BucketReconciler{
		Client: c, Cells: cellsOf(backend), Now: func() time.Time { return reconcileNow },
	}
	for _, opt := range opts {
		opt(r)
	}
	return r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: "assets"})
}

func storageCell(name string, weight int32) *paasv1beta1.StorageCell {
	c := &paasv1beta1.StorageCell{}
	c.Name = name
	c.Spec.State = paasv1beta1.StorageCellActive
	c.Spec.Weight = weight
	return c
}

// seedDefaultCell registers the single `default` cell unless the test already
// registered cells of its own.
func seedDefaultCell(t *testing.T, c client.Client) {
	t.Helper()
	var cells paasv1beta1.StorageCellList
	require.NoError(t, c.List(context.Background(), &cells))
	if len(cells.Items) == 0 {
		require.NoError(t, c.Create(context.Background(), storageCell(paasv1beta1.DefaultStorageCell, 1)))
	}
}

func bucketGone(t *testing.T, c client.Client) bool {
	t.Helper()
	var b paasv1beta1.Bucket
	return apierrors.IsNotFound(c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: "assets"}, &b))
}

func TestBucketReconciler_createsVersionedPhysicalBucketNamedFromUID(t *testing.T) {
	c := newClient(t, liveBucket())
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.Equal(t, []string{"bkt-1234-uid"}, be.ensured)
	require.Equal(t, []string{"bkt-1234-uid"}, be.versioned)
	got := getBucket(t, c, "assets")
	require.Equal(t, "bkt-1234-uid", got.Status.PhysicalName)
	require.True(t, got.Status.VersioningEnabled)
	require.True(t, apimeta.IsStatusConditionTrue(got.Status.Conditions, paasv1beta1.ConditionBucketReady))
}

func TestBucketReconciler_recordsDefaultCellInStatus(t *testing.T) {
	c := newClient(t, liveBucket())

	_, err := reconcileBucket(t, c, &fakeBackend{})

	require.NoError(t, err)
	require.Equal(t, paasv1beta1.DefaultStorageCell, getBucket(t, c, "assets").Status.Cell)
	require.Equal(t, "default", paasv1beta1.DefaultStorageCell)
}

func TestBucketReconciler_isIdempotent(t *testing.T) {
	c := newClient(t, liveBucket())
	be := &fakeBackend{}
	_, err := reconcileBucket(t, c, be)
	require.NoError(t, err)

	_, err = reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.True(t, getBucket(t, c, "assets").Status.VersioningEnabled)
}

func TestBucketReconciler_addsFinalizerWhenMissing(t *testing.T) {
	b := liveBucket()
	b.Finalizers = nil
	c := newClient(t, b)

	_, err := reconcileBucket(t, c, &fakeBackend{})

	require.NoError(t, err)
	require.Contains(t, getBucket(t, c, "assets").Finalizers, paasv1beta1.BucketFinalizer)
}

func TestBucketReconciler_marksNotReadyAndRetriesWhenBackendCreateFails(t *testing.T) {
	c := newClient(t, liveBucket())
	be := &fakeBackend{ensureErr: errors.New("seaweedfs down")}

	_, err := reconcileBucket(t, c, be)

	require.Error(t, err)
	got := getBucket(t, c, "assets")
	require.False(t, got.Status.VersioningEnabled)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBucketReady)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Empty(t, be.versioned, "versioning is only enabled on a bucket that exists")
}

func TestBucketReconciler_neverReportsReadyWithoutVersioning(t *testing.T) {
	c := newClient(t, liveBucket())
	be := &fakeBackend{versionErr: errors.New("boom")}

	_, err := reconcileBucket(t, c, be)

	require.Error(t, err)
	got := getBucket(t, c, "assets")
	require.False(t, got.Status.VersioningEnabled)
	require.False(t, apimeta.IsStatusConditionTrue(got.Status.Conditions, paasv1beta1.ConditionBucketReady))
}

func TestBucketReconciler_refusesBucketWhoseNamespaceDoesNotMatchItsProject(t *testing.T) {
	b := liveBucket()
	b.Spec.ProjectID = "someone-else"
	c := newClient(t, b)
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.Empty(t, be.ensured)
	cond := apimeta.FindStatusCondition(getBucket(t, c, "assets").Status.Conditions, paasv1beta1.ConditionBucketReady)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "InvalidProject", cond.Reason)
}

func TestBucketReconciler_keepsBucketAndRequeuesDuringTheGracePeriod(t *testing.T) {
	b := liveBucket()
	at := metav1.NewTime(reconcileNow.Add(-24 * time.Hour))
	b.Spec.DeletionRequestedAt = &at
	c := newClient(t, b)
	be := &fakeBackend{}

	res, err := reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.False(t, bucketGone(t, c))
	require.Nil(t, getBucket(t, c, "assets").DeletionTimestamp)
	require.Equal(t, 6*24*time.Hour, res.RequeueAfter)
	require.Empty(t, be.deleted)
}

func TestBucketReconciler_deletesTheCRDOnceTheGracePeriodHasPassed(t *testing.T) {
	b := liveBucket()
	at := metav1.NewTime(reconcileNow.Add(-storage.DefaultDeletionGracePeriod))
	b.Spec.DeletionRequestedAt = &at
	c := newClient(t, b)

	_, err := reconcileBucket(t, c, &fakeBackend{})

	require.NoError(t, err)
	require.NotNil(t, getBucket(t, c, "assets").DeletionTimestamp, "the finalizer keeps it until the purge")
}

func TestBucketReconciler_honoursACustomGracePeriod(t *testing.T) {
	b := liveBucket()
	at := metav1.NewTime(reconcileNow.Add(-2 * time.Hour))
	b.Spec.DeletionRequestedAt = &at
	c := newClient(t, b)
	r := &storage.BucketReconciler{Client: c, Cells: cellsOf(&fakeBackend{}), GracePeriod: time.Hour, Now: func() time.Time { return reconcileNow }}

	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: "assets"})

	require.NoError(t, err)
	require.NotNil(t, getBucket(t, c, "assets").DeletionTimestamp)
}

func TestBucketReconciler_restoredBucketIsNotRequeuedForDeletion(t *testing.T) {
	c := newClient(t, liveBucket())

	res, err := reconcileBucket(t, c, &fakeBackend{})

	require.NoError(t, err)
	require.Zero(t, res.RequeueAfter)
}

func deletingBucket() *paasv1beta1.Bucket {
	b := liveBucket()
	now := metav1.NewTime(reconcileNow)
	b.DeletionTimestamp = &now
	return b
}

func TestBucketReconciler_purgesOnlyTheUIDDerivedBucketThenReleasesTheFinalizer(t *testing.T) {
	b := deletingBucket()
	b.Status.PhysicalName = "bkt-tampered" // never trusted for a purge
	b.Status.Cell = paasv1beta1.DefaultStorageCell
	c := newClient(t, b)
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.Equal(t, []string{"bkt-1234-uid"}, be.deleted)
	require.True(t, bucketGone(t, c))
}

func TestBucketReconciler_keepsTheFinalizerWhenThePurgeFails(t *testing.T) {
	b := deletingBucket()
	b.Status.Cell = paasv1beta1.DefaultStorageCell
	c := newClient(t, b)
	be := &fakeBackend{delErr: errors.New("seaweedfs down")}

	_, err := reconcileBucket(t, c, be)

	require.Error(t, err)
	require.Contains(t, getBucket(t, c, "assets").Finalizers, paasv1beta1.BucketFinalizer)
}

func TestBucketReconciler_doesNotPurgeBucketWhoseNamespaceDoesNotMatchItsProject(t *testing.T) {
	b := deletingBucket()
	b.Spec.ProjectID = "someone-else"
	c := newClient(t, b)
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.Empty(t, be.deleted)
	require.True(t, bucketGone(t, c), "the finalizer is released so the CRD is not stuck")
}

func TestBucketReconciler_ignoresAMissingBucket(t *testing.T) {
	_, err := reconcileBucket(t, newClient(t), &fakeBackend{})

	require.NoError(t, err)
}

func withNotifications(rec *captureNotifications) func(*storage.BucketReconciler) {
	return func(r *storage.BucketReconciler) { r.Notifications = rec }
}

func TestBucketReconciler_notifiesOnceWhenProvisioningStartsFailing(t *testing.T) {
	// Arrange
	c := newClient(t, liveBucket())
	be := &fakeBackend{ensureErr: errors.New("seaweedfs down")}
	rec := &captureNotifications{}

	// Act: the controller retries the failing reconcile
	_, _ = reconcileBucket(t, c, be, withNotifications(rec))
	_, _ = reconcileBucket(t, c, be, withNotifications(rec))

	// Assert
	require.Len(t, rec.events, 1)
	e := rec.events[0]
	require.Equal(t, "bucket.failed", e.EventType)
	require.Equal(t, platformevents.ScopeProject, e.Scope)
	require.Equal(t, platformevents.SeverityError, e.Severity)
	require.Equal(t, testProject, e.ProjectID)
	require.JSONEq(t, `{"bucket_name":"assets","reason":"BackendFailure"}`, e.Payload)
}

func TestBucketReconciler_notifiesAgainWhenARecoveredBucketFailsAgain(t *testing.T) {
	c := newClient(t, liveBucket())
	rec := &captureNotifications{}
	_, _ = reconcileBucket(t, c, &fakeBackend{ensureErr: errors.New("down")}, withNotifications(rec))
	_, err := reconcileBucket(t, c, &fakeBackend{}, withNotifications(rec))
	require.NoError(t, err)

	_, _ = reconcileBucket(t, c, &fakeBackend{versionErr: errors.New("down")}, withNotifications(rec))

	require.Len(t, rec.events, 2)
}

func TestBucketReconciler_doesNotNotifyWhenProvisioningSucceeds(t *testing.T) {
	c := newClient(t, liveBucket())
	rec := &captureNotifications{}

	_, err := reconcileBucket(t, c, &fakeBackend{}, withNotifications(rec))

	require.NoError(t, err)
	require.Empty(t, rec.events)
}

// orderBackend records whether status.cell was already persisted when the
// SeaweedFS bucket was created.
type orderBackend struct {
	fakeBackend
	t            *testing.T
	c            client.Client
	cellAtCreate string
}

func (o *orderBackend) EnsureBucket(ctx context.Context, name string) error {
	o.cellAtCreate = getBucket(o.t, o.c, "assets").Status.Cell
	return o.fakeBackend.EnsureBucket(ctx, name)
}

func TestBucketReconciler_assignsTheLeastLoadedCellBeforeCreatingTheBucket(t *testing.T) {
	other := existingBucket("other", testProject)
	other.Status.Cell = "a"
	c := newClient(t, liveBucket(), other, storageCell("a", 1), storageCell("b", 1))
	be := &orderBackend{t: t, c: c}

	_, err := reconcileBucket(t, c, &be.fakeBackend, func(r *storage.BucketReconciler) { r.Cells = cellsOf(be) })

	require.NoError(t, err)
	require.Equal(t, "b", be.cellAtCreate, "status.cell must be persisted before EnsureBucket")
	require.Equal(t, "b", getBucket(t, c, "assets").Status.Cell)
}

func TestBucketReconciler_keepsTheAssignedCellWhenCreateFailsAndRetries(t *testing.T) {
	c := newClient(t, liveBucket(), storageCell("a", 1))
	be := &fakeBackend{ensureErr: errors.New("seaweedfs down")}

	_, err := reconcileBucket(t, c, be)
	require.Error(t, err)
	require.Equal(t, "a", getBucket(t, c, "assets").Status.Cell)

	// A cell registered later must not pull the bucket away on the retry.
	require.NoError(t, c.Create(context.Background(), storageCell("0", 100)))
	be.ensureErr = nil
	_, err = reconcileBucket(t, c, be)
	require.NoError(t, err)
	require.Equal(t, "a", getBucket(t, c, "assets").Status.Cell)
}

func TestBucketReconciler_marksCellNotFoundAndCreatesNothingWithoutAnActiveCell(t *testing.T) {
	c := newClient(t, liveBucket(), func() *paasv1beta1.StorageCell {
		cell := storageCell("a", 1)
		cell.Spec.State = paasv1beta1.StorageCellReadOnly
		return cell
	}())
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be)

	require.Error(t, err)
	require.Empty(t, be.ensured)
	got := getBucket(t, c, "assets")
	require.Empty(t, got.Status.Cell)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBucketReady)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "CellNotFound", cond.Reason)
}

func TestBucketReconciler_purgeOfABucketWithoutACellDeletesNothingAndReleasesTheFinalizer(t *testing.T) {
	b := liveBucket()
	b.DeletionTimestamp = &metav1.Time{Time: reconcileNow}
	c := newClient(t, b)
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be)

	require.NoError(t, err)
	require.Empty(t, be.deleted)
	require.True(t, bucketGone(t, c))
}

// cellMap resolves cells by name; an unknown name is ErrCellNotFound.
type cellMap map[string]storage.CellClient

func (m cellMap) Get(_ context.Context, name string) (storage.CellClient, error) {
	if c, ok := m[name]; ok {
		return c, nil
	}
	return storage.CellClient{}, storage.ErrCellNotFound
}

func TestBucketReconciler_usesTheClientOfTheBucketsOwnCell(t *testing.T) {
	b := liveBucket()
	b.Status.Cell = "b"
	c := newClient(t, b, storageCell("a", 1), storageCell("b", 1))
	beA, beB := &fakeBackend{}, &fakeBackend{}

	_, err := reconcileBucket(t, c, beA, func(r *storage.BucketReconciler) {
		r.Cells = cellMap{"a": {Backend: beA}, "b": {Backend: beB}}
	})

	require.NoError(t, err)
	require.Empty(t, beA.ensured)
	require.Equal(t, []string{"bkt-" + string(testUID)}, beB.ensured)
}

func TestBucketReconciler_marksCellNotFoundWhenTheAssignedCellHasNoClient(t *testing.T) {
	b := liveBucket()
	b.Status.Cell = "gone"
	c := newClient(t, b, storageCell("gone", 1))
	be := &fakeBackend{}

	_, err := reconcileBucket(t, c, be, func(r *storage.BucketReconciler) { r.Cells = cellMap{} })

	require.ErrorIs(t, err, storage.ErrCellNotFound)
	require.Empty(t, be.ensured)
	cond := apimeta.FindStatusCondition(getBucket(t, c, "assets").Status.Conditions, paasv1beta1.ConditionBucketReady)
	require.NotNil(t, cond)
	require.Equal(t, metav1.ConditionFalse, cond.Status)
	require.Equal(t, "CellNotFound", cond.Reason)
}

func TestBucketReconciler_keepsTheFinalizerWhenThePurgeCellHasNoClient(t *testing.T) {
	b := liveBucket()
	b.Status.Cell = "gone"
	b.DeletionTimestamp = &metav1.Time{Time: reconcileNow}
	c := newClient(t, b)

	_, err := reconcileBucket(t, c, &fakeBackend{}, func(r *storage.BucketReconciler) { r.Cells = cellMap{} })

	require.ErrorIs(t, err, storage.ErrCellNotFound)
	require.False(t, bucketGone(t, c), "the SeaweedFS bucket may still exist; do not release the finalizer")
}

// hangingBackend never answers: it returns only when the call's context ends,
// like a SeaweedFS whose cluster is unreachable.
type hangingBackend struct{ fakeBackend }

func (h *hangingBackend) EnsureBucket(ctx context.Context, _ string) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestBucketReconciler_aHangingCellTimesOutAndDoesNotStopOtherCells(t *testing.T) {
	// Arrange
	hung := liveBucket()
	hung.Status.Cell = "a"
	other := existingBucket("other", testProject)
	other.UID = "other-uid"
	other.Finalizers = []string{paasv1beta1.BucketFinalizer}
	other.Status.Cell = "b"
	c := newClient(t, hung, other, storageCell("a", 1), storageCell("b", 1))
	beA, beB := &hangingBackend{}, &fakeBackend{}
	cells := cellMap{"a": {Backend: beA}, "b": {Backend: beB}}
	configure := func(r *storage.BucketReconciler) {
		r.Cells = cells
		r.CellCallTimeout = 50 * time.Millisecond
	}

	// Act
	start := time.Now()
	_, errA := reconcileBucket(t, c, &fakeBackend{}, configure)
	elapsed := time.Since(start)
	r := &storage.BucketReconciler{Client: c, Cells: cells, CellCallTimeout: time.Second, Now: func() time.Time { return reconcileNow }}
	_, errB := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: "other"})

	// Assert
	require.ErrorIs(t, errA, context.DeadlineExceeded)
	require.Less(t, elapsed, 5*time.Second)
	cond := apimeta.FindStatusCondition(getBucket(t, c, "assets").Status.Conditions, paasv1beta1.ConditionBucketReady)
	require.NotNil(t, cond)
	require.Equal(t, "BackendFailure", cond.Reason)
	require.NoError(t, errB)
	require.Equal(t, []string{"bkt-other-uid"}, beB.ensured)
}

func TestBucketReconciler_recordsCellCallMetricsLabelledByCell(t *testing.T) {
	// Arrange
	reader := sdkmetric.NewManualReader()
	metrics, err := storage.NewCellMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	require.NoError(t, err)
	b := liveBucket()
	b.Status.Cell = "b"
	c := newClient(t, b, storageCell("b", 1))
	be := &fakeBackend{ensureErr: errors.New("boom")}

	// Act
	_, _ = reconcileBucket(t, c, be, func(r *storage.BucketReconciler) {
		r.Cells = cellMap{"b": {Backend: be}}
		r.CellMetrics = metrics
	})

	// Assert
	var rm metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(context.Background(), &rm))
	var found bool
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "minerva.storage.cell.calls" {
				continue
			}
			for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
				cell, _ := dp.Attributes.Value("cell")
				op, _ := dp.Attributes.Value("operation")
				res, _ := dp.Attributes.Value("result")
				if cell.AsString() == "b" && op.AsString() == "ensure_bucket" && res.AsString() == "error" && dp.Value == 1 {
					found = true
				}
			}
		}
	}
	require.True(t, found, "expected one failed ensure_bucket call for cell b")
}
