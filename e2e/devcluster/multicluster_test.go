package devcluster

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/envensure"
	"github.com/lon9/minerva/pkg/kubeclient"
	"github.com/lon9/minerva/services/application"
	"github.com/lon9/minerva/services/orchestrator"
)

// secondKubeconfigEnv names the kubeconfig of a second workload cluster, e.g.
// `kind create cluster --name minerva-dev-2 --kubeconfig <path>` with the CRDs
// from config/crd/bases applied. The Orchestrator's own prerequisites (gVisor,
// Cilium) are not needed: the checks below only create Namespaces and CRs.
const secondKubeconfigEnv = "MINERVA_DEV_CLUSTER2_KUBECONFIG"

func firstKubeconfigPath(t *testing.T) string {
	t.Helper()
	if path := os.Getenv(kubeconfigEnv); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	return filepath.Join(home, ".local/state/minerva/dev-cluster/kubeconfig")
}

type staticDirectory struct{ info envensure.Info }

func (d staticDirectory) GetEnvironment(_ context.Context, projectID, environmentID string) (envensure.Info, error) {
	if projectID != d.info.ProjectID || environmentID != d.info.ID {
		return envensure.Info{}, envensure.ErrEnvironmentNotFound
	}
	return d.info, nil
}

func exists(ctx context.Context, t *testing.T, c client.Client, key types.NamespacedName, obj client.Object) bool {
	t.Helper()
	err := c.Get(ctx, key, obj)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

// TestMultiCluster_EnvironmentAndApplicationLandOnlyOnTheirWorkloadCluster runs
// the admin services' wiring (kubeclient.Registry behind a Routed client,
// envensure, the Application service) against two real apiservers and checks
// ADR-0097's placement rule: a Project's Environment, its Namespace and its
// Applications exist on the cluster the Project Service names, and nowhere else.
func TestMultiCluster_EnvironmentAndApplicationLandOnlyOnTheirWorkloadCluster(t *testing.T) {
	second := os.Getenv(secondKubeconfigEnv)
	if second == "" {
		t.Skipf("set %s to a second dev cluster's kubeconfig to run", secondKubeconfigEnv)
	}
	c := connectCluster(t) // the first cluster, "a"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// Arrange
	registry := kubeclient.NewRegistry(map[string]string{"a": firstKubeconfigPath(t), "b": second})
	clusterA, err := registry.Client("a")
	require.NoError(t, err)
	clusterB, err := registry.Client("b")
	require.NoError(t, err)
	routed := kubeclient.NewRouted(registry)
	projectID, environmentID := uuid.New().String(), uuid.New().String()
	dir := staticDirectory{info: envensure.Info{ID: environmentID, ProjectID: projectID, Name: "Production", ClusterID: "b"}}
	onB := kubeclient.WithCluster(ctx, "b")
	envKey := types.NamespacedName{Name: paasv1beta1.NamespaceName(environmentID)}
	orchestratorB := &orchestrator.EnvironmentReconciler{Client: clusterB, Config: c.config}
	t.Cleanup(func() {
		bg := context.Background()
		env := &paasv1beta1.Environment{Name: envKey.Name}
		if err := clusterB.Delete(bg, env); err == nil {
			_, _ = orchestratorB.Reconcile(bg, ctrl.Request{NamespacedName: envKey})
		}
	})

	// Act 1: the first write bootstraps the Environment CR, but nothing is ready yet.
	ensureErr := envensure.New(routed, dir).Ensure(onB, projectID, environmentID)

	// Assert 1
	var notReady *envensure.NamespaceNotReadyError
	require.True(t, errors.As(ensureErr, &notReady), "got %v, want NamespaceNotReadyError until the Orchestrator ran", ensureErr)
	require.True(t, exists(ctx, t, clusterB, envKey, &paasv1beta1.Environment{}), "Environment CR missing on cluster b")
	require.False(t, exists(ctx, t, clusterA, envKey, &paasv1beta1.Environment{}), "Environment CR leaked onto cluster a")

	// Act 2: the Orchestrator of cluster b bootstraps the Namespace; then an Application is created.
	_, err = orchestratorB.Reconcile(ctx, ctrl.Request{NamespacedName: envKey})
	require.NoError(t, err)
	app, err := application.NewService(routed, dir).CreateApplication(onB, application.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, DisplayName: "multi", Kind: paasv1beta1.ApplicationKindWeb, Name: "multi",
	})

	// Assert 2
	require.NoError(t, err)
	ns := paasv1beta1.NamespaceName(environmentID)
	require.True(t, exists(ctx, t, clusterB, types.NamespacedName{Name: ns}, &corev1.Namespace{}), "Namespace missing on cluster b")
	require.False(t, exists(ctx, t, clusterA, types.NamespacedName{Name: ns}, &corev1.Namespace{}), "Namespace leaked onto cluster a")
	key := types.NamespacedName{Namespace: ns, Name: app.Name}
	require.True(t, exists(ctx, t, clusterB, key, &paasv1beta1.Application{}), "Application missing on cluster b")
	require.False(t, exists(ctx, t, clusterA, key, &paasv1beta1.Application{}), "Application leaked onto cluster a")

	// A request that names no cluster must fail closed with two clusters configured.
	err = envensure.New(routed, dir).Ensure(ctx, projectID, environmentID)
	require.ErrorIs(t, err, kubeclient.ErrNoClusterInContext)
}
