package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func TestVolumeReconciler_realAPIServerAcceptsTheClaimAndRunsTheLifecycle(t *testing.T) {
	// Arrange
	c := startBareEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: volNamespace}))
	vol := testVolume(nil)
	vol.UID, vol.Generation, vol.ResourceVersion = "", 0, ""
	require.NoError(t, c.Create(ctx, vol))
	r := &VolumeReconciler{Client: c}
	key := types.NamespacedName{Namespace: volNamespace, Name: volName}

	// Act
	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert: the API server accepts the claim, it is owned by the Volume, and it stays Pending
	// (no Pod has used it, and there is no provisioner here)
	require.NoError(t, err)
	require.NoError(t, c.Get(ctx, key, vol))
	var pvc corev1.PersistentVolumeClaim
	require.NoError(t, c.Get(ctx, key, &pvc))
	require.Equal(t, vol.UID, pvc.OwnerReferences[0].UID)
	require.Equal(t, paasv1beta1.VolumePhasePending, vol.Status.Phase)

	// Act: the Volume is deleted
	require.NoError(t, c.Delete(ctx, vol))
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
	require.NoError(t, err)

	// Assert: the claim is deleting (the API server's pvc-protection finalizer holds it while a Pod
	// could use it), so the Volume is held and reported as Deleting
	require.NoError(t, c.Get(ctx, key, &pvc))
	require.NotNil(t, pvc.DeletionTimestamp)
	require.NoError(t, c.Get(ctx, key, vol))
	require.Equal(t, paasv1beta1.VolumePhaseDeleting, vol.Status.Phase)

	// Act: the protection controller lets go, and the next pass releases the Volume
	pvc.Finalizers = nil
	require.NoError(t, c.Update(ctx, &pvc))
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(c.Get(ctx, key, vol)))
}

func TestVolumeReconciler_realAPIServerAcceptsAReadWriteManyClaim(t *testing.T) {
	// Arrange
	c := startBareEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: volNamespace}))
	vol := rwxVolume()
	vol.UID, vol.Generation, vol.ResourceVersion = "", 0, ""
	require.NoError(t, c.Create(ctx, vol))
	r := &VolumeReconciler{Client: c, Config: Config{VolumeRWXStorageClass: "shared"}}
	key := types.NamespacedName{Namespace: volNamespace, Name: volName}

	// Act
	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert
	require.NoError(t, err)
	var pvc corev1.PersistentVolumeClaim
	require.NoError(t, c.Get(ctx, key, &pvc))
	require.Equal(t, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}, pvc.Spec.AccessModes)
	require.Equal(t, "shared", *pvc.Spec.StorageClassName)
}
