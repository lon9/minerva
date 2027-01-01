package orchestrator

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// startDatabaseEnvtest boots a real kube-apiserver with the paas CRDs plus
// stand-ins for CNPG's Cluster and ScheduledBackup, which are not vendored.
func startDatabaseEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run `make test-orchestrator`")
	}
	env := &envtest.Environment{
		CRDDirectoryPaths: []string{"../../config/crd/bases"},
		CRDs: []*apiextensionsv1.CustomResourceDefinition{
			standInCRD(DatabaseClusterGVK, "clusters", true),
			standInCRD(DatabaseScheduledBackupGVK, "scheduledbackups", false),
			standInCRD(DatabaseContentsGVK, "databases", true),
			standInCRD(DatabaseObjectStoreGVK, "objectstores", false),
		},
		ErrorIfCRDPathMissing: true,
	}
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

func TestDatabaseReconciler_realAPIServerAcceptsTheObjectsAndRunsTheLifecycle(t *testing.T) {
	// Arrange
	c := startDatabaseEnvtest(t)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: dbNamespace}))
	db := testDatabase(nil)
	db.UID, db.Generation, db.ResourceVersion = "", 0, ""
	require.NoError(t, c.Create(ctx, db))
	r := &DatabaseReconciler{Client: c, Config: Config{DatabaseBackupObjectStore: "database-backups"}}
	key := types.NamespacedName{Namespace: dbNamespace, Name: dbName}

	// Act
	_, err := r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert: the Cluster is owned by the Database
	require.NoError(t, err)
	require.NoError(t, c.Get(ctx, key, db))
	cluster := &unstructured.Unstructured{}
	cluster.SetGroupVersionKind(DatabaseClusterGVK)
	require.NoError(t, c.Get(ctx, key, cluster))
	require.Equal(t, db.UID, cluster.GetOwnerReferences()[0].UID)
	require.Equal(t, paasv1beta1.DatabasePhaseProvisioning, db.Status.Phase)

	// Act: CNPG reports a healthy cluster
	require.NoError(t, unstructured.SetNestedMap(cluster.Object, healthy(1), "status"))
	require.NoError(t, c.Status().Update(ctx, cluster))
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert
	require.NoError(t, err)
	require.NoError(t, c.Get(ctx, key, db))
	require.Equal(t, paasv1beta1.DatabasePhaseReady, db.Status.Phase)

	// Act: delete; the finalizer deletes the Cluster, and no volumes exist in envtest
	require.NoError(t, c.Delete(ctx, db))
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})
	require.NoError(t, err)
	_, err = r.Reconcile(ctx, reconcile.Request{NamespacedName: key})

	// Assert
	require.NoError(t, err)
	require.True(t, apierrors.IsNotFound(c.Get(ctx, key, &paasv1beta1.Database{})))
}
