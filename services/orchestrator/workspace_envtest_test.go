package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	reconcile "sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Against a real API server: the Environment reconciler installs the policies, the Pod passes the
// server's validation and gets a UID, and losing it fails the Workspace.
func TestWorkspaceReconciler_withARealAPIServer(t *testing.T) {
	c := startEnvtest(t, standInCRD(CiliumNetworkPolicyGVK, "ciliumnetworkpolicies", false))
	ctx := context.Background()
	cfg := validConfig()
	cfg.WorkspacesEnabled = true
	require.NoError(t, c.Create(ctx, &nodev1.RuntimeClass{ObjectMeta: metav1.ObjectMeta{Name: runtimeClassGVisor}, Handler: "runsc"}))
	env := createEnv(t, c, "e1", "p1")
	envReconciler := &EnvironmentReconciler{Client: c, Config: cfg}
	_, err := envReconciler.Reconcile(ctx, reconcile.Request{NamespacedName: types.NamespacedName{Name: env.Name}})
	require.NoError(t, err)

	ws := newWorkspace(func(ws *paasv1beta1.Workspace) {
		ws.UID = ""
		ws.Spec.ExpireTime = metav1.NewTime(time.Now().Add(time.Hour))
		ws.Spec.Network = paasv1beta1.WorkspaceNetworkInternet
	})
	require.NoError(t, c.Create(ctx, ws))
	r := &WorkspaceReconciler{Client: c}
	request := reconcile.Request{NamespacedName: client.ObjectKeyFromObject(ws)}

	_, err = r.Reconcile(ctx, request)
	require.NoError(t, err)

	var pod corev1.Pod
	require.NoError(t, c.Get(ctx, request.NamespacedName, &pod))
	require.NoError(t, c.Get(ctx, request.NamespacedName, ws))
	require.Equal(t, string(pod.UID), ws.Status.PodUID)

	require.NoError(t, c.Delete(ctx, &pod, client.GracePeriodSeconds(0)))
	_, err = r.Reconcile(ctx, request)
	require.NoError(t, err)

	require.NoError(t, c.Get(ctx, request.NamespacedName, ws))
	require.Equal(t, paasv1beta1.WorkspacePhaseFailed, ws.Status.Phase)
}
