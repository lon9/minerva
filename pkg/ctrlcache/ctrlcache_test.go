package ctrlcache

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
)

func TestPodsWithLabel_cacheSeesOnlyLabelledPods(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; run with setup-envtest")
	}
	env := &envtest.Environment{}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	direct, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, direct.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns"}}))
	mk := func(name string, labels map[string]string) {
		require.NoError(t, direct.Create(ctx, &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "ns", Labels: labels},
			Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "x"}}},
		}))
	}
	mk("mine", map[string]string{"paas.dev/application-id": "a"})
	mk("other", map[string]string{"app": "someone-else"})

	opts, err := Options(PodsWithLabel("paas.dev/application-id"))
	require.NoError(t, err)
	opts.Scheme = scheme
	c, err := cache.New(cfg, opts)
	require.NoError(t, err)
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go func() { _ = c.Start(runCtx) }()
	require.True(t, c.WaitForCacheSync(runCtx))

	var pods corev1.PodList
	require.Eventually(t, func() bool {
		require.NoError(t, c.List(ctx, &pods))
		return len(pods.Items) > 0
	}, 10*time.Second, 50*time.Millisecond)
	require.Len(t, pods.Items, 1)
	require.Equal(t, "mine", pods.Items[0].Name)
}

func TestOptions_stripsManagedFields(t *testing.T) {
	opts, err := Options()
	require.NoError(t, err)
	require.NotNil(t, opts.DefaultTransform)
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "p", ManagedFields: []metav1.ManagedFieldsEntry{{Manager: "kubelet"}}}}
	out, err := opts.DefaultTransform(pod)
	require.NoError(t, err)
	require.Empty(t, out.(*corev1.Pod).ManagedFields)
}
