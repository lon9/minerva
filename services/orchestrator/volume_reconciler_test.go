package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	volNamespace = "env-vol"
	volName      = "vol-abcdefghij"
)

func testVolume(mutate func(*paasv1beta1.Volume)) *paasv1beta1.Volume {
	v := &paasv1beta1.Volume{
		ObjectMeta: metav1.ObjectMeta{Name: volName, Namespace: volNamespace, UID: "vol-uid", Generation: 1},
		Spec:       paasv1beta1.VolumeSpec{Name: "uploads", DisplayName: "uploads", SizeGB: 10, DeletionProtection: true},
	}
	if mutate != nil {
		mutate(v)
	}
	return v
}

type volHarness struct {
	t   *testing.T
	c   client.Client
	cfg Config
}

func newVolHarness(t *testing.T, funcs *interceptor.Funcs, objs ...client.Object) *volHarness {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	b := fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).WithStatusSubresource(&paasv1beta1.Volume{})
	if funcs != nil {
		b = b.WithInterceptorFuncs(*funcs)
	}
	return &volHarness{t: t, c: b.Build()}
}

func (h *volHarness) reconcile() reconcile.Result {
	h.t.Helper()
	r := &VolumeReconciler{Client: h.c, Config: h.cfg}
	res, err := r.Reconcile(context.Background(), reconcile.Request{NamespacedName: types.NamespacedName{Namespace: volNamespace, Name: volName}})
	require.NoError(h.t, err)
	return res
}

func (h *volHarness) volume() *paasv1beta1.Volume {
	h.t.Helper()
	var v paasv1beta1.Volume
	require.NoError(h.t, h.c.Get(context.Background(), types.NamespacedName{Namespace: volNamespace, Name: volName}, &v))
	return &v
}

func (h *volHarness) pvc() (*corev1.PersistentVolumeClaim, error) {
	var p corev1.PersistentVolumeClaim
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: volNamespace, Name: volName}, &p)
	return &p, err
}

func (h *volHarness) setPVC(mutate func(*corev1.PersistentVolumeClaim)) {
	h.t.Helper()
	p, err := h.pvc()
	require.NoError(h.t, err)
	mutate(p)
	// A PVC's status is its own subresource: spec/metadata and status are written separately.
	status := p.Status.DeepCopy()
	require.NoError(h.t, h.c.Update(context.Background(), p))
	p.Status = *status
	require.NoError(h.t, h.c.Status().Update(context.Background(), p))
}

func TestVolumeReconciler_createsAReadWriteOncePVCOwnedByTheVolume(t *testing.T) {
	// Arrange
	h := newVolHarness(t, nil, testVolume(nil))
	h.cfg.VolumeStorageClass = "fast"

	// Act
	h.reconcile()

	// Assert
	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, pvc.Spec.AccessModes)
	require.Equal(t, resource.MustParse("10Gi"), pvc.Spec.Resources.Requests[corev1.ResourceStorage])
	require.Equal(t, "fast", *pvc.Spec.StorageClassName)
	require.Equal(t, volName, pvc.Labels[paasv1beta1.LabelVolumeID])
	require.True(t, metav1.IsControlledBy(pvc, h.volume()), "the PVC is owned by the Volume")
	require.True(t, controllerutil.ContainsFinalizer(h.volume(), paasv1beta1.VolumeFinalizer))
}

func TestVolumeReconciler_usesTheClusterDefaultClassWhenNoneIsConfigured(t *testing.T) {
	h := newVolHarness(t, nil, testVolume(nil))

	h.reconcile()

	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Nil(t, pvc.Spec.StorageClassName)
}

func TestVolumeReconciler_aPVCNoPodHasUsedIsPendingNotFailed(t *testing.T) {
	// Arrange: WaitForFirstConsumer keeps the PVC Pending until a Pod uses it.
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()

	// Act
	h.reconcile()

	// Assert
	v := h.volume()
	require.Equal(t, paasv1beta1.VolumePhasePending, v.Status.Phase)
	ready := conditionOf(v.Status.Conditions, paasv1beta1.ConditionVolumeReady)
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, reasonWaitingForFirstConsumer, ready.Reason)
}

func TestVolumeReconciler_aBoundPVCMakesTheVolumeReady(t *testing.T) {
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()
	h.setPVC(func(p *corev1.PersistentVolumeClaim) {
		p.Status.Phase = corev1.ClaimBound
		p.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("10Gi")}
	})

	h.reconcile()

	v := h.volume()
	require.Equal(t, paasv1beta1.VolumePhaseBound, v.Status.Phase)
	require.Equal(t, int32(10), v.Status.CapacityGB)
	require.Equal(t, metav1.ConditionTrue, conditionOf(v.Status.Conditions, paasv1beta1.ConditionVolumeReady).Status)
	require.Equal(t, int64(1), v.Status.ObservedGeneration)
}

func TestVolumeReconciler_aLostPVCFailsTheVolume(t *testing.T) {
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()
	h.setPVC(func(p *corev1.PersistentVolumeClaim) { p.Status.Phase = corev1.ClaimLost })

	h.reconcile()

	require.Equal(t, paasv1beta1.VolumePhaseFailed, h.volume().Status.Phase)
}

func TestVolumeReconciler_growsThePVCWhenTheSizeGrows(t *testing.T) {
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()
	v := h.volume()
	v.Spec.SizeGB = 20
	require.NoError(t, h.c.Update(context.Background(), v))

	h.reconcile()

	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Equal(t, resource.MustParse("20Gi"), pvc.Spec.Resources.Requests[corev1.ResourceStorage])
}

func TestVolumeReconciler_neverShrinksThePVC(t *testing.T) {
	// Arrange: the CRD refuses a smaller size, but the reconciler must not rely on that alone.
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()
	v := h.volume()
	v.Spec.SizeGB = 5
	require.NoError(t, h.c.Update(context.Background(), v))

	h.reconcile()

	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Equal(t, resource.MustParse("10Gi"), pvc.Spec.Resources.Requests[corev1.ResourceStorage])
}

func TestVolumeReconciler_aClassThatCannotExpandIsReportedNotRetriedHot(t *testing.T) {
	// Arrange: the API server refuses the resize when the StorageClass has no expansion.
	refuse := interceptor.Funcs{Update: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.UpdateOption) error {
		if _, ok := obj.(*corev1.PersistentVolumeClaim); ok {
			return apierrors.NewForbidden(schema.GroupResource{Resource: "persistentvolumeclaims"}, volName, nil)
		}
		return c.Update(ctx, obj, opts...)
	}}
	h := newVolHarness(t, &refuse, testVolume(nil))
	h.reconcile()
	h.setPVCDirect(10)
	v := h.volume()
	v.Spec.SizeGB = 20
	require.NoError(t, h.c.Update(context.Background(), v))

	// Act
	res := h.reconcile()

	// Assert: reported, with a back-off requeue, and the Volume is not Failed (the data is fine)
	got := h.volume()
	require.NotEqual(t, paasv1beta1.VolumePhaseFailed, got.Status.Phase)
	ready := conditionOf(got.Status.Conditions, paasv1beta1.ConditionVolumeReady)
	require.Equal(t, reasonResizeFailed, ready.Reason)
	require.Positive(t, res.RequeueAfter)
}

// setPVCDirect marks the PVC bound at gb without going through the refusing interceptor.
func (h *volHarness) setPVCDirect(gb int) {
	h.t.Helper()
	p, err := h.pvc()
	require.NoError(h.t, err)
	p.Status.Phase = corev1.ClaimBound
	p.Status.Capacity = corev1.ResourceList{corev1.ResourceStorage: *resource.NewQuantity(int64(gb)<<30, resource.BinarySI)}
	require.NoError(h.t, h.c.Status().Update(context.Background(), p))
}

func TestVolumeReconciler_deleteRemovesThePVCThenReleasesTheVolume(t *testing.T) {
	// Arrange
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()
	require.NoError(t, h.c.Delete(context.Background(), h.volume()))

	// Act
	res := h.reconcile()

	// Assert: the PVC is deleted; with the fake client it is gone at once, so the next pass releases
	_, err := h.pvc()
	require.True(t, apierrors.IsNotFound(err))
	require.Positive(t, res.RequeueAfter, "re-checks until the PVC is gone")

	h.reconcile()
	var v paasv1beta1.Volume
	err = h.c.Get(context.Background(), types.NamespacedName{Namespace: volNamespace, Name: volName}, &v)
	require.True(t, apierrors.IsNotFound(err), "the finalizer is released once the PVC is gone")
}

func TestVolumeReconciler_deleteWaitsWhileThePVCIsStillThere(t *testing.T) {
	// Arrange: the PVC carries its own finalizer (pvc-protection) while a Pod uses it
	h := newVolHarness(t, nil, testVolume(nil))
	h.reconcile()
	h.setPVC(func(p *corev1.PersistentVolumeClaim) { p.Finalizers = []string{"kubernetes.io/pvc-protection"} })
	require.NoError(t, h.c.Delete(context.Background(), h.volume()))

	// Act
	h.reconcile()
	h.reconcile()

	// Assert: still held, and reported as Deleting
	v := h.volume()
	require.True(t, controllerutil.ContainsFinalizer(v, paasv1beta1.VolumeFinalizer))
	require.Equal(t, paasv1beta1.VolumePhaseDeleting, v.Status.Phase)
}

func conditionOf(conds []metav1.Condition, t string) metav1.Condition {
	for _, c := range conds {
		if c.Type == t {
			return c
		}
	}
	return metav1.Condition{}
}

func rwxVolume() *paasv1beta1.Volume {
	return testVolume(func(v *paasv1beta1.Volume) { v.Spec.AccessMode = paasv1beta1.VolumeAccessModeReadWriteMany })
}

func TestVolumeReconciler_aReadWriteManyVolumeGetsAReadWriteManyPVCOnTheRWXClass(t *testing.T) {
	// Arrange
	h := newVolHarness(t, nil, rwxVolume())
	h.cfg.VolumeStorageClass = "fast"
	h.cfg.VolumeRWXStorageClass = "shared"

	// Act
	h.reconcile()

	// Assert
	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}, pvc.Spec.AccessModes)
	require.Equal(t, "shared", *pvc.Spec.StorageClassName)
}

func TestVolumeReconciler_aReadWriteOnceVolumeIgnoresTheRWXClass(t *testing.T) {
	h := newVolHarness(t, nil, testVolume(nil))
	h.cfg.VolumeStorageClass = "fast"
	h.cfg.VolumeRWXStorageClass = "shared"

	h.reconcile()

	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, pvc.Spec.AccessModes)
	require.Equal(t, "fast", *pvc.Spec.StorageClassName)
}

func TestVolumeReconciler_aReadWriteManyVolumeWaitsWhenRWXIsNotEnabled(t *testing.T) {
	// Arrange: no RWX class configured
	h := newVolHarness(t, nil, rwxVolume())
	h.cfg.VolumeStorageClass = "fast"

	// Act
	h.reconcile()
	h.reconcile()

	// Assert: no claim is made on the RWO class, and the Volume is Pending, not Failed
	_, err := h.pvc()
	require.True(t, apierrors.IsNotFound(err), "no PVC without an RWX class")
	v := h.volume()
	require.Equal(t, paasv1beta1.VolumePhasePending, v.Status.Phase)
	ready := conditionOf(v.Status.Conditions, paasv1beta1.ConditionVolumeReady)
	require.Equal(t, metav1.ConditionFalse, ready.Status)
	require.Equal(t, reasonRWXNotEnabled, ready.Reason)
}

func TestVolumeReconciler_aReadWriteManyVolumeProceedsOnceRWXIsEnabled(t *testing.T) {
	// Arrange
	h := newVolHarness(t, nil, rwxVolume())
	h.reconcile()
	h.cfg.VolumeRWXStorageClass = "shared"

	// Act
	h.reconcile()

	// Assert
	pvc, err := h.pvc()
	require.NoError(t, err)
	require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}, pvc.Spec.AccessModes)
}

func TestVolumeReconciler_deletingAVolumeBlockedOnRWXReleasesIt(t *testing.T) {
	// Arrange: a blocked Volume has no PVC, so delete must not wait for one
	h := newVolHarness(t, nil, rwxVolume())
	h.reconcile()
	require.NoError(t, h.c.Delete(context.Background(), h.volume()))

	// Act
	h.reconcile()

	// Assert
	var v paasv1beta1.Volume
	err := h.c.Get(context.Background(), types.NamespacedName{Namespace: volNamespace, Name: volName}, &v)
	require.True(t, apierrors.IsNotFound(err))
}

func TestVolumeReconciler_aPendingClaimOfAnImmediateClassIsProvisioning(t *testing.T) {
	// Arrange: an Immediate class creates the disk without waiting for a Pod.
	mode := storagev1.VolumeBindingImmediate
	class := &storagev1.StorageClass{ObjectMeta: metav1.ObjectMeta{Name: "rwx"}, Provisioner: "p", VolumeBindingMode: &mode}
	h := newVolHarness(t, nil, class, testVolume(nil))
	h.cfg.VolumeStorageClass = "rwx"
	h.reconcile()

	// Act
	h.reconcile()

	// Assert
	ready := conditionOf(h.volume().Status.Conditions, paasv1beta1.ConditionVolumeReady)
	require.Equal(t, reasonVolumeProvisioning, ready.Reason)
}
