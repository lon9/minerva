package orchestrator

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/reconcileconc"
)

const (
	// volumeDeletePoll is how often a deleting Volume re-checks that its PVC is gone; the PVC
	// waits for the Pods that use it, which is not a watched event on the Volume.
	volumeDeletePoll = 5 * time.Second
	// volumeResizeRetry is the back-off after the API server refuses a resize, so a StorageClass
	// that cannot expand is reported without being retried hot.
	volumeResizeRetry = time.Minute

	reasonVolumeBound             = "Bound"
	reasonWaitingForFirstConsumer = "WaitingForFirstConsumer"
	reasonVolumeProvisioning      = "Provisioning"
	reasonRWXNotEnabled           = "RWXNotEnabled"
	reasonVolumeLost              = "VolumeLost"
	reasonResizeFailed            = "ResizeFailed"
)

// VolumeReconciler turns a Volume into a ReadWriteOnce PersistentVolumeClaim and maps the
// claim's progress back onto Volume.status (ADR-0176). It never deletes data on its own: the
// PVC goes only when the Volume does.
type VolumeReconciler struct {
	// MaxConcurrentReconciles is the worker count (pkg/reconcileconc); 0 keeps controller-runtime's 1.
	MaxConcurrentReconciles int
	client.Client
	Config Config
	// APIReader reads the StorageClass without an informer. Nil uses Client.
	APIReader client.Reader
}

// Reconcile drives one Volume to the state its spec describes.
func (r *VolumeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var vol paasv1beta1.Volume
	if err := r.Get(ctx, req.NamespacedName, &vol); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !vol.DeletionTimestamp.IsZero() {
		requeue, err := r.finalize(ctx, &vol)
		return ctrl.Result{RequeueAfter: requeue}, err
	}
	if controllerutil.AddFinalizer(&vol, paasv1beta1.VolumeFinalizer) {
		if err := r.Update(ctx, &vol); err != nil {
			return ctrl.Result{}, err
		}
	}
	requeue, err := r.reconcileVolume(ctx, &vol)
	if apierrors.IsConflict(err) {
		return ctrl.Result{RequeueAfter: conflictRequeueDelay}, nil
	}
	return ctrl.Result{RequeueAfter: requeue}, err
}

func (r *VolumeReconciler) reconcileVolume(ctx context.Context, vol *paasv1beta1.Volume) (time.Duration, error) {
	if !rwxEnabledFor(vol, r.Config) {
		// Nothing is claimed on the wrong class; the platform may enable RWX later.
		return 0, r.setStatus(ctx, vol, volumeObservation{
			Phase: paasv1beta1.VolumePhasePending, Reason: reasonRWXNotEnabled,
			Message: "ReadWriteMany volumes are not enabled on this platform",
		})
	}
	pvc, err := r.ensureClaim(ctx, vol)
	if err != nil {
		return 0, err
	}
	var resizeErr error
	have := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
	if want := volumeQuantity(vol.Spec.SizeGB); have.Cmp(want) < 0 {
		pvc.Spec.Resources.Requests = corev1.ResourceList{corev1.ResourceStorage: want}
		resizeErr = r.Update(ctx, pvc)
		if apierrors.IsConflict(resizeErr) {
			return 0, resizeErr
		}
	}
	obs := observeVolume(vol, pvc)
	if obs.Reason == reasonWaitingForFirstConsumer {
		immediate, err := r.bindsImmediately(ctx, pvc)
		if err != nil {
			return 0, err
		}
		if immediate {
			obs.Reason, obs.Message = reasonVolumeProvisioning, "the volume is being provisioned"
		}
	}
	var requeue time.Duration
	if resizeErr != nil {
		// Refused (no volume expansion on the class, or a quota): the data is fine, so the Volume
		// keeps its phase and says why it did not grow.
		obs.Reason, obs.Message = reasonResizeFailed, resizeErr.Error()
		requeue = volumeResizeRetry
	}
	return requeue, r.setStatus(ctx, vol, obs)
}

// ensureClaim creates the PVC if it is missing and returns it as it stands. Everything but the
// storage request is immutable on a PVC, so nothing else is ever rewritten.
func (r *VolumeReconciler) ensureClaim(ctx context.Context, vol *paasv1beta1.Volume) (*corev1.PersistentVolumeClaim, error) {
	var pvc corev1.PersistentVolumeClaim
	err := r.Get(ctx, client.ObjectKeyFromObject(vol), &pvc)
	if err == nil {
		return &pvc, nil
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}
	desired := buildVolumeClaim(vol, r.Config)
	if err := controllerutil.SetControllerReference(vol, desired, r.Scheme()); err != nil {
		return nil, err
	}
	if err := r.Create(ctx, desired); err != nil {
		return nil, err
	}
	return desired, nil
}

// rwxEnabledFor is false only for a ReadWriteMany Volume on a platform with no RWX class.
func rwxEnabledFor(vol *paasv1beta1.Volume, cfg Config) bool {
	return vol.Spec.AccessMode != paasv1beta1.VolumeAccessModeReadWriteMany || cfg.VolumeRWXStorageClass != ""
}

// buildVolumeClaim is the PVC of vol. The class is the platform's one (Config.VolumeStorageClass);
// empty leaves the cluster default.
func buildVolumeClaim(vol *paasv1beta1.Volume, cfg Config) *corev1.PersistentVolumeClaim {
	var class *string
	mode := corev1.ReadWriteOnce
	className := cfg.VolumeStorageClass
	if vol.Spec.AccessMode == paasv1beta1.VolumeAccessModeReadWriteMany {
		mode, className = corev1.ReadWriteMany, cfg.VolumeRWXStorageClass
	}
	if className != "" {
		class = &className
	}
	return &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name: vol.Name, Namespace: vol.Namespace,
			Labels: map[string]string{paasv1beta1.LabelVolumeID: vol.Name},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes:      []corev1.PersistentVolumeAccessMode{mode},
			StorageClassName: class,
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: volumeQuantity(vol.Spec.SizeGB)},
			},
		},
	}
}

func volumeQuantity(gb int32) resource.Quantity {
	return *resource.NewQuantity(int64(gb)<<30, resource.BinarySI)
}

// finalize deletes the PVC and holds the Volume until it is gone, so a Volume recreated under
// the same name never meets the old data.
func (r *VolumeReconciler) finalize(ctx context.Context, vol *paasv1beta1.Volume) (time.Duration, error) {
	if !controllerutil.ContainsFinalizer(vol, paasv1beta1.VolumeFinalizer) {
		return 0, nil
	}
	var pvc corev1.PersistentVolumeClaim
	err := r.Get(ctx, client.ObjectKeyFromObject(vol), &pvc)
	switch {
	case apierrors.IsNotFound(err):
		controllerutil.RemoveFinalizer(vol, paasv1beta1.VolumeFinalizer)
		return 0, client.IgnoreNotFound(r.Update(ctx, vol))
	case err != nil:
		return 0, err
	}
	if pvc.DeletionTimestamp.IsZero() {
		if err := r.Delete(ctx, &pvc); client.IgnoreNotFound(err) != nil {
			return 0, err
		}
	}
	return volumeDeletePoll, r.setStatus(ctx, vol, volumeObservation{
		Phase: paasv1beta1.VolumePhaseDeleting, Reason: reasonDeleting, Message: "waiting for the volume claim to be removed",
		CapacityGB: vol.Status.CapacityGB,
	})
}

// volumeObservation is what the PVC says about a Volume.
type volumeObservation struct {
	Phase      paasv1beta1.VolumePhase
	Reason     string
	Message    string
	CapacityGB int32
}

// bindsImmediately reports whether the claim's class provisions without waiting for a Pod. A
// missing class counts too: nothing a Pod does would provision such a claim. A claim without a
// class (no default class) keeps waiting for its consumer.
func (r *VolumeReconciler) bindsImmediately(ctx context.Context, pvc *corev1.PersistentVolumeClaim) (bool, error) {
	if pvc.Spec.StorageClassName == nil {
		return false, nil
	}
	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}
	var class storagev1.StorageClass
	if err := reader.Get(ctx, types.NamespacedName{Name: *pvc.Spec.StorageClassName}, &class); err != nil {
		if apierrors.IsNotFound(err) {
			return true, nil
		}
		return false, fmt.Errorf("volume: get StorageClass %s: %w", *pvc.Spec.StorageClassName, err)
	}
	return class.VolumeBindingMode == nil || *class.VolumeBindingMode == storagev1.VolumeBindingImmediate, nil
}

// observeVolume maps a PVC onto a Volume's phase. A Pending claim is not an error: with
// WaitForFirstConsumer it stays Pending until the first Pod uses it.
func observeVolume(vol *paasv1beta1.Volume, pvc *corev1.PersistentVolumeClaim) volumeObservation {
	capacity := pvc.Status.Capacity[corev1.ResourceStorage]
	obs := volumeObservation{CapacityGB: int32(capacity.Value() >> 30)}
	switch pvc.Status.Phase {
	case corev1.ClaimBound:
		obs.Phase, obs.Reason = paasv1beta1.VolumePhaseBound, reasonVolumeBound
		if obs.CapacityGB < vol.Spec.SizeGB {
			obs.Reason, obs.Message = reasonResizing, "the volume is growing to the requested size"
		}
	case corev1.ClaimLost:
		obs.Phase, obs.Reason = paasv1beta1.VolumePhaseFailed, reasonVolumeLost
		obs.Message = "the volume claim lost its underlying volume"
	default:
		obs.Phase, obs.Reason = paasv1beta1.VolumePhasePending, reasonWaitingForFirstConsumer
		obs.Message = "the volume is provisioned when an Application or Job first uses it"
	}
	return obs
}

// setStatus records the observation, skipping the write when nothing changed.
func (r *VolumeReconciler) setStatus(ctx context.Context, vol *paasv1beta1.Volume, obs volumeObservation) error {
	updated := vol.DeepCopy()
	updated.Status.ObservedGeneration = vol.Generation
	updated.Status.Phase = obs.Phase
	updated.Status.CapacityGB = obs.CapacityGB
	ready := metav1.ConditionFalse
	if obs.Phase == paasv1beta1.VolumePhaseBound {
		ready = metav1.ConditionTrue
	}
	upsertCondition(&updated.Status.Conditions, metav1.Condition{
		Type: paasv1beta1.ConditionVolumeReady, Status: ready, Reason: obs.Reason, Message: obs.Message, ObservedGeneration: vol.Generation,
	}, time.Now())
	if equality.Semantic.DeepEqual(vol.Status, updated.Status) {
		return nil
	}
	if err := r.Status().Update(ctx, updated); err != nil {
		return fmt.Errorf("volume: update status of %s: %w", vol.Name, err)
	}
	vol.Status = updated.Status
	vol.ResourceVersion = updated.ResourceVersion
	return nil
}

// SetupWithManager registers the reconciler for Volume objects, waking it when the PVC it owns
// binds, grows or is lost.
func (r *VolumeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&paasv1beta1.Volume{}).
		Owns(&corev1.PersistentVolumeClaim{}).
		WithOptions(reconcileconc.Options(r.MaxConcurrentReconciles)).
		Complete(r)
}
