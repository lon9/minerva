package orchestrator

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func startKVEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-orchestrator`")
	}
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../config/crd/bases"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	return c
}

func TestKVStoreReconciler_realAPIServerAcceptsTheObjectsAndRunsTheLifecycle(t *testing.T) {
	// Arrange
	c := startKVEnvtest(t)
	ctx := context.Background()
	key := kvKey()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: key.Namespace}}))
	kv := testKVStore(nil)
	kv.UID, kv.Generation, kv.ResourceVersion = "", 0, ""
	require.NoError(t, c.Create(ctx, kv))
	r := &KVStoreReconciler{Client: c, Notifications: &captureEvents{}}
	reconcileOnce := func() {
		t.Helper()
		_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
		require.NoError(t, err)
	}
	report := func(mutate func(*appsv1.DeploymentStatus)) {
		t.Helper()
		var d appsv1.Deployment
		require.NoError(t, c.Get(ctx, key, &d))
		d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation}
		mutate(&d.Status)
		require.NoError(t, c.Status().Update(ctx, &d))
	}
	phase := func() paasv1beta1.KVPhase {
		t.Helper()
		require.NoError(t, c.Get(ctx, key, kv))
		return kv.Status.Phase
	}

	// Act: first reconcile
	reconcileOnce()

	// Assert: the real apiserver accepts the Deployment and Service, owned by the KVStore
	var dep appsv1.Deployment
	require.NoError(t, c.Get(ctx, key, &dep))
	require.Equal(t, kv.UID, dep.OwnerReferences[0].UID)
	require.NoError(t, c.Get(ctx, client.ObjectKey{Namespace: key.Namespace, Name: kv.Spec.Name}, &corev1.Service{}))
	require.Equal(t, paasv1beta1.KVPhaseProvisioning, phase())

	// Act: the Pod is up
	report(func(s *appsv1.DeploymentStatus) {
		s.Replicas, s.UpdatedReplicas, s.ReadyReplicas, s.AvailableReplicas = 1, 1, 1, 1
	})
	reconcileOnce()

	// Assert
	require.Equal(t, paasv1beta1.KVPhaseReady, phase())

	// Act: suspend while the old Pod is still terminating
	require.NoError(t, c.Get(ctx, key, kv))
	kv.Spec.Suspended = true
	require.NoError(t, c.Update(ctx, kv))
	reconcileOnce()
	one := int32(1)
	report(func(s *appsv1.DeploymentStatus) { s.TerminatingReplicas = &one })
	reconcileOnce()

	// Assert: not Stopped until the Pod is gone
	require.NoError(t, c.Get(ctx, key, &dep))
	require.Equal(t, int32(0), *dep.Spec.Replicas)
	require.Equal(t, paasv1beta1.KVPhaseUpdating, phase())

	// Act
	report(func(*appsv1.DeploymentStatus) {})
	reconcileOnce()

	// Assert
	require.Equal(t, paasv1beta1.KVPhaseStopped, phase())

	// Act: delete; the finalizer lets go once the Deployment is gone (no GC in envtest)
	require.NoError(t, c.Delete(ctx, kv))
	for range 3 {
		reconcileOnce()
	}

	// Assert
	require.True(t, apierrors.IsNotFound(c.Get(ctx, key, &paasv1beta1.KVStore{})))
}
