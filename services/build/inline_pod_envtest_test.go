package build_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	nodev1 "k8s.io/api/node/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

// startPodEnvtest boots a real kube-apiserver so the Pod an inline Build produces
// goes through the API's own validation, which the fake client does not run (for
// example the rules for a ConfigMap volume's item paths). It skips when
// KUBEBUILDER_ASSETS is unset; point it at the envtest binaries to run it, as
// `make test-crds` does for ./apis/....
func startPodEnvtest(t *testing.T) client.Client {
	t.Helper()
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("KUBEBUILDER_ASSETS not set; set it to the envtest binaries")
	}
	env := &envtest.Environment{}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, env.Stop()) })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	ctx := context.Background()
	require.NoError(t, c.Create(ctx, &corev1.Namespace{Name: testNS}))
	require.NoError(t, c.Create(ctx, &nodev1.RuntimeClass{Name: "gvisor", Handler: "runsc"}))
	return c
}

func functionPodConfig() build.ReconcilerConfig {
	cfg := reconcilerConfig()
	cfg.FunctionBuildpacks = build.BuildpacksProfileConfig{
		Image: "gcr.io/buildpacks/builder:google-24", RunImage: "gcr.io/buildpacks/google-24/run:latest", UID: 33, GID: 33,
	}
	return cfg
}

func TestNewPod_inlineBuildPodIsAcceptedByTheAPIServer(t *testing.T) {
	// Arrange
	c := startPodEnvtest(t)
	b := inlineBuild(paasv1beta1.BuilderBuildpacks)
	b.Spec.BuildpacksProfile = paasv1beta1.BuildpacksProfileFunction
	b.Spec.Source = inlineBuildSource(
		paasv1beta1.InlineFile{Path: "index.js", Content: "x"},
		paasv1beta1.InlineFile{Path: "lib/deep/util.js", Content: "y"},
		paasv1beta1.InlineFile{Path: "a..b/c.js", Content: "z"},
	)
	pod, err := build.NewPod(b, functionPodConfig())
	require.NoError(t, err)

	// Act
	err = c.Create(context.Background(), pod)

	// Assert
	require.NoError(t, err)
}

func TestNewPod_theAPIServerRefusesAConfigMapItemPathStartingWithTwoDots(t *testing.T) {
	// This is why the services reject any path element starting with "..": the Pod
	// would otherwise only fail at creation, after the Build was accepted.
	c := startPodEnvtest(t)
	b := inlineBuild(paasv1beta1.BuilderBuildpacks)
	b.Spec.BuildpacksProfile = paasv1beta1.BuildpacksProfileFunction
	b.Spec.Source = inlineBuildSource(paasv1beta1.InlineFile{Path: "..hidden/a.js", Content: "x"})
	pod, err := build.NewPod(b, functionPodConfig())
	require.NoError(t, err)

	err = c.Create(context.Background(), pod)

	require.Error(t, err)
}
