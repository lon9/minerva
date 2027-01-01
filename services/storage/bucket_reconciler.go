package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/source"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

// DefaultDeletionGracePeriod is how long a soft-deleted Bucket can still be
// restored before it is purged (ADR-0072 Decision 4).
const DefaultDeletionGracePeriod = 7 * 24 * time.Hour

const (
	reasonProvisioned    = "Provisioned"
	reasonBackendFailure = "BackendFailure"
	reasonInvalidProject = "InvalidProject"
	reasonCellNotFound   = "CellNotFound"
)

// BucketBackend is the SeaweedFS management surface storage-controller needs.
// Every method must be idempotent: creating an existing bucket, enabling
// versioning twice and deleting a missing bucket are all successes.
type BucketBackend interface {
	EnsureBucket(ctx context.Context, physicalName string) error
	// EnableVersioning turns versioning on. There is deliberately no way to
	// turn it off: versioning is what protects objects from being overwritten
	// (ADR-0065 Decision 2).
	EnableVersioning(ctx context.Context, physicalName string) error
	DeleteBucket(ctx context.Context, physicalName string) error
	// Ping reports whether the cell's S3 endpoint answers (CellProber).
	Ping(ctx context.Context) error
}

// BucketReconciler makes the SeaweedFS bucket behind each Bucket CRD exist
// with versioning enabled, and purges it after the soft-delete grace period.
type BucketReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	// Cells resolves status.cell to the SeaweedFS clients of that cell.
	Cells CellResolver
	// CellCallTimeout bounds each call to a cell's SeaweedFS; zero means DefaultCellCallTimeout.
	CellCallTimeout time.Duration
	// CellMetrics records calls per cell. Nil records nothing.
	CellMetrics *CellMetrics
	// GracePeriod is the soft-delete window; zero means DefaultDeletionGracePeriod.
	GracePeriod time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Notifications receives bucket.failed when provisioning starts failing.
	// Nil means nothing is published.
	Notifications platformevents.Recorder
}

// physicalName derives the SeaweedFS bucket name from the CRD's UID, so a
// recreated Bucket of the same name is a different bucket (ADR-0072 Decision 1).
func physicalName(b *paasv1beta1.Bucket) string { return "bkt-" + string(b.UID) }

// inOwnNamespace reports whether the Bucket sits in the storage Namespace of
// the project its spec names. Anything else was not created by storage-admin
// and must never be provisioned or purged.
func inOwnNamespace(b *paasv1beta1.Bucket) bool {
	return b.Spec.ProjectID != "" && b.Namespace == NamespaceName(b.Spec.ProjectID)
}

func (r *BucketReconciler) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *BucketReconciler) gracePeriod() time.Duration {
	if r.GracePeriod > 0 {
		return r.GracePeriod
	}
	return DefaultDeletionGracePeriod
}

// Reconcile drives one Bucket.
func (r *BucketReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var b paasv1beta1.Bucket
	if err := r.Get(ctx, req.NamespacedName, &b); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !b.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.purge(ctx, &b)
	}
	if !controllerutil.ContainsFinalizer(&b, paasv1beta1.BucketFinalizer) {
		controllerutil.AddFinalizer(&b, paasv1beta1.BucketFinalizer)
		if err := r.Update(ctx, &b); err != nil {
			return ctrl.Result{}, err
		}
	}
	if !inOwnNamespace(&b) {
		slog.Warn("bucket is not in its project's storage namespace; ignoring", "bucket", client.ObjectKeyFromObject(&b).String())
		return ctrl.Result{}, r.setReady(ctx, &b, metav1.ConditionFalse, reasonInvalidProject, "bucket is not in its project's storage namespace")
	}
	remaining, expired := r.graceRemaining(&b)
	if expired {
		// The finalizer holds the CRD until purge has removed the SeaweedFS bucket.
		return ctrl.Result{}, client.IgnoreNotFound(r.Delete(ctx, &b))
	}
	if err := r.provision(ctx, &b); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: remaining}, nil
}

// graceRemaining reports how long until a soft-deleted Bucket expires; zero
// remaining with expired=false means it is not soft-deleted.
func (r *BucketReconciler) graceRemaining(b *paasv1beta1.Bucket) (remaining time.Duration, expired bool) {
	if b.Spec.DeletionRequestedAt == nil {
		return 0, false
	}
	left := b.Spec.DeletionRequestedAt.Add(r.gracePeriod()).Sub(r.now())
	if left <= 0 {
		return 0, true
	}
	return left, false
}

// provision creates the bucket and turns versioning on, and only then reports
// Ready: a bucket without versioning would let objects be overwritten.
func (r *BucketReconciler) provision(ctx context.Context, b *paasv1beta1.Bucket) error {
	if err := r.ensureCell(ctx, b); err != nil {
		return err
	}
	cell, err := r.cellClient(ctx, b)
	if err != nil {
		return err
	}
	name := physicalName(b)
	if err := r.callCell(ctx, b.Status.Cell, opEnsureBucket, func(c context.Context) error {
		return cell.Backend.EnsureBucket(c, name)
	}); err != nil {
		return r.failed(ctx, b, "create bucket", err)
	}
	if err := r.callCell(ctx, b.Status.Cell, opEnableVersioning, func(c context.Context) error {
		return cell.Backend.EnableVersioning(c, name)
	}); err != nil {
		return r.failed(ctx, b, "enable versioning", err)
	}
	b.Status.PhysicalName = name
	b.Status.VersioningEnabled = true
	return r.setReady(ctx, b, metav1.ConditionTrue, reasonProvisioned, "bucket exists with versioning enabled")
}

// cellClient returns the client of the cell the Bucket was placed in. A cell
// that does not exist (or cannot be built) is reported on the Bucket as
// Ready=False/CellNotFound and retried, without touching other cells' Buckets.
func (r *BucketReconciler) cellClient(ctx context.Context, b *paasv1beta1.Bucket) (CellClient, error) {
	cell, err := r.Cells.Get(ctx, b.Status.Cell)
	if err == nil {
		return cell, nil
	}
	if errors.Is(err, ErrCellNotFound) {
		if sErr := r.setReady(ctx, b, metav1.ConditionFalse, reasonCellNotFound, "storage cell "+b.Status.Cell+" does not exist"); sErr != nil {
			return CellClient{}, sErr
		}
	}
	return CellClient{}, fmt.Errorf("storage: resolve cell for %s: %w", client.ObjectKeyFromObject(b), err)
}

// ensureCell places a Bucket in a storage cell the first time it is seen and
// persists the choice before anything is created in SeaweedFS, so a failed
// create is retried in the same cell. status.cell never changes afterwards.
func (r *BucketReconciler) ensureCell(ctx context.Context, b *paasv1beta1.Bucket) error {
	if b.Status.Cell != "" {
		return nil
	}
	var cells paasv1beta1.StorageCellList
	if err := r.List(ctx, &cells); err != nil {
		return fmt.Errorf("storage: list storage cells: %w", err)
	}
	var buckets paasv1beta1.BucketList
	if err := r.List(ctx, &buckets); err != nil {
		return fmt.Errorf("storage: list buckets: %w", err)
	}
	assigned := make(map[string]int)
	for i := range buckets.Items {
		if c := buckets.Items[i].Status.Cell; c != "" {
			assigned[c]++
		}
	}
	cell, err := AssignCell(cells.Items, assigned)
	if err != nil {
		if sErr := r.setReady(ctx, b, metav1.ConditionFalse, reasonCellNotFound, "no storage cell can take this bucket"); sErr != nil {
			return sErr
		}
		return fmt.Errorf("storage: assign cell for %s: %w", client.ObjectKeyFromObject(b), err)
	}
	b.Status.Cell = cell
	if err := r.Status().Update(ctx, b); err != nil {
		b.Status.Cell = ""
		return fmt.Errorf("storage: record cell for %s: %w", client.ObjectKeyFromObject(b), err)
	}
	return nil
}

func (r *BucketReconciler) failed(ctx context.Context, b *paasv1beta1.Bucket, step string, cause error) error {
	b.Status.VersioningEnabled = false
	alreadyFailing := apimeta.IsStatusConditionFalse(b.Status.Conditions, paasv1beta1.ConditionBucketReady) &&
		apimeta.FindStatusCondition(b.Status.Conditions, paasv1beta1.ConditionBucketReady).Reason == reasonBackendFailure
	if err := r.setReady(ctx, b, metav1.ConditionFalse, reasonBackendFailure, step+" failed"); err != nil {
		return err
	}
	// Only the transition into failure is sent: the controller retries a
	// failing bucket on every backoff, which must not flood the project.
	if !alreadyFailing && r.Notifications != nil {
		r.Notifications.Record(ctx, platformevents.Event{
			EventType: notificationEventTypeBucketFailed,
			Scope:     platformevents.ScopeProject,
			Severity:  platformevents.SeverityError,
			ProjectID: b.Spec.ProjectID,
			Payload:   bucketNotificationPayload(b.Name, reasonBackendFailure),
		})
	}
	return fmt.Errorf("storage: %s for %s: %w", step, client.ObjectKeyFromObject(b), cause)
}

func (r *BucketReconciler) setReady(ctx context.Context, b *paasv1beta1.Bucket, status metav1.ConditionStatus, reason, message string) error {
	apimeta.SetStatusCondition(&b.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionBucketReady, Status: status, Reason: reason, Message: message,
		ObservedGeneration: b.Generation,
	})
	return r.Status().Update(ctx, b)
}

// purge removes the SeaweedFS bucket, then releases the finalizer. Only the
// UID-derived name is ever deleted (never status.physicalName), and only for
// a Bucket in its own project's Namespace.
func (r *BucketReconciler) purge(ctx context.Context, b *paasv1beta1.Bucket) error {
	if !controllerutil.ContainsFinalizer(b, paasv1beta1.BucketFinalizer) {
		return nil
	}
	switch {
	case b.Status.Cell == "":
		// No cell was ever assigned, so nothing was created in any SeaweedFS.
	case inOwnNamespace(b):
		cell, err := r.Cells.Get(ctx, b.Status.Cell)
		if err != nil {
			return fmt.Errorf("storage: purge %s: resolve cell: %w", client.ObjectKeyFromObject(b), err)
		}
		if err := r.callCell(ctx, b.Status.Cell, opDeleteBucket, func(c context.Context) error {
			return cell.Backend.DeleteBucket(c, physicalName(b))
		}); err != nil {
			return fmt.Errorf("storage: purge %s: %w", client.ObjectKeyFromObject(b), err)
		}
	default:
		slog.Warn("not purging a bucket outside its project's storage namespace", "bucket", client.ObjectKeyFromObject(b).String())
	}
	controllerutil.RemoveFinalizer(b, paasv1beta1.BucketFinalizer)
	return client.IgnoreNotFound(r.Update(ctx, b))
}

// SetupWithManager registers the reconciler for Bucket CRDs.
func (r *BucketReconciler) SetupWithManager(mgr ctrl.Manager) error {
	events := make(chan event.GenericEvent)
	if err := mgr.Add(&CellProber{Reader: r.Client, Cells: r.Cells, Events: events, Timeout: r.CellCallTimeout}); err != nil {
		return fmt.Errorf("storage: add the cell prober: %w", err)
	}
	return ctrl.NewControllerManagedBy(mgr).For(&paasv1beta1.Bucket{}).
		WatchesRawSource(source.Channel(events, &handler.EnqueueRequestForObject{})).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
