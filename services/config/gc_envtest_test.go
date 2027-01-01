package config_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// More revisions than one list page (kubeclient.DefaultPageSize = 500), against a
// real kube-apiserver so the Limit / Continue handling is the server's, not a fake's.
const revisionsAcrossPages = 1100

func TestGarbageCollector_SweepsMoreRevisionsThanOneListPageAgainstARealAPIServer(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run with setup-envtest")
	}
	// Arrange
	env := &envtest.Environment{CRDDirectoryPaths: []string{"../../config/crd/bases"}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, paasv1beta1.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNS}}))

	store := newSecretStore()
	for rev := int32(1); rev <= revisionsAcrossPages; rev++ {
		require.NoError(t, c.Create(ctx, revisionWithSecret(store, "web", rev)))
	}
	// Revision 1 is the oldest, so only a Release pin keeps it.
	pin := releasePinning("rel", paasv1beta1.ConfigRevisionName("web", 1))
	pin.Spec.RolloutStrategy.Type = paasv1beta1.RolloutRollingUpdate // the real CRD requires a strategy
	require.NoError(t, c.Create(ctx, pin))

	// Act
	res, err := newCollector(c, store).Collect(ctx)

	// Assert: all but the newest 3 and the pinned one are gone, seen across pages.
	require.NoError(t, err)
	require.Len(t, res.DeletedRevisions, revisionsAcrossPages-3-1)
	var left paasv1beta1.ConfigRevisionList
	require.NoError(t, c.List(ctx, &left))
	require.Len(t, left.Items, 4)
	require.True(t, revisionExists(t, c, "web", 1))
	require.True(t, revisionExists(t, c, "web", revisionsAcrossPages))
}
