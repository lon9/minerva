package build_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

func inlineBuild(builder paasv1beta1.Builder) *paasv1beta1.Build {
	b := gitBuild(builder)
	b.Spec.Source = inlineBuildSource(
		paasv1beta1.InlineFile{Path: "index.js", Content: "exports.hello = () => 'hi'"},
		paasv1beta1.InlineFile{Path: "lib/util.js", Content: "module.exports = {}"},
	)
	return b
}

func volumeByName(t *testing.T, vs []corev1.Volume, name string) corev1.Volume {
	t.Helper()
	for _, v := range vs {
		if v.Name == name {
			return v
		}
	}
	require.FailNow(t, "volume not found", name)
	return corev1.Volume{}
}

func inlineConfigMapKey() types.NamespacedName {
	return types.NamespacedName{Namespace: testNS, Name: testBuildName + "-src"}
}

func TestNewPod_inlineSourceIsMaterializedInsteadOfCloned(t *testing.T) {
	// Arrange
	b := inlineBuild(paasv1beta1.BuilderBuildpacks)
	b.Spec.BuildpacksProfile = paasv1beta1.BuildpacksProfileFunction
	cfg := reconcilerConfig()
	cfg.FunctionBuildpacks = build.BuildpacksProfileConfig{
		Image: "gcr.io/buildpacks/builder:google-24", RunImage: "gcr.io/buildpacks/google-24/run:latest", UID: 33, GID: 33,
	}

	// Act
	pod, err := build.NewPod(b, cfg)

	// Assert
	require.NoError(t, err)
	names := make([]string, 0, len(pod.Spec.InitContainers))
	for _, c := range pod.Spec.InitContainers {
		names = append(names, c.Name)
	}
	require.Equal(t, []string{"materialize", "run-image", "build"}, names)

	step := pod.Spec.InitContainers[0]
	require.Equal(t, cfg.GitImage, step.Image)
	require.Equal(t, []string{"/inline-source", "/workspace/src", "index.js", "lib/util.js"}, step.Args,
		"the paths are positional arguments, never spliced into the script")
	require.Equal(t, int64(33), *step.SecurityContext.RunAsUser, "same identity as the build step, which reads the files")
	require.True(t, *step.SecurityContext.RunAsNonRoot)

	src := volumeByName(t, pod.Spec.Volumes, "inline-source")
	require.NotNil(t, src.ConfigMap)
	require.Equal(t, testBuildName+"-src", src.ConfigMap.Name)
	require.Equal(t, []corev1.KeyToPath{{Key: "f0", Path: "index.js"}, {Key: "f1", Path: "lib/util.js"}}, src.ConfigMap.Items)

	var mounted *corev1.VolumeMount
	for i, m := range step.VolumeMounts {
		if m.Name == "inline-source" {
			mounted = &step.VolumeMounts[i]
		}
	}
	require.NotNil(t, mounted)
	require.True(t, mounted.ReadOnly)
	require.Equal(t, "/inline-source", mounted.MountPath)

	for _, c := range pod.Spec.InitContainers[1:] {
		for _, m := range c.VolumeMounts {
			require.NotEqual(t, "inline-source", m.Name, "only the materialize step sees the ConfigMap")
		}
	}
}

func TestNewPod_inlineSourceWithoutFilesIsInvalid(t *testing.T) {
	b := inlineBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Inline.Files = nil

	_, err := build.NewPod(b, reconcilerConfig())

	require.Error(t, err)
	require.NotErrorIs(t, err, build.ErrUnsupportedSource)
}

func TestInlineSourceConfigMapName_isTheBuildNameWithASrcSuffix(t *testing.T) {
	require.Equal(t, "build-aaaaaaaaaa-src", build.InlineSourceConfigMapName("build-aaaaaaaaaa"))
}

func TestBuildReconciler_inlineSourceIsCopiedIntoABuildOwnedConfigMapBeforeThePodStarts(t *testing.T) {
	// Arrange
	c := reconcilerClient(t, inlineBuild(paasv1beta1.BuilderBuildKit))

	// Act
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	// Assert
	var cm corev1.ConfigMap
	require.NoError(t, c.Get(context.Background(), inlineConfigMapKey(), &cm))
	require.Equal(t, map[string]string{"f0": "exports.hello = () => 'hi'", "f1": "module.exports = {}"}, cm.Data)
	require.True(t, metav1.IsControlledBy(&cm, getBuild(t, c)), "it goes away with the Build")
	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	require.Equal(t, "materialize", pod.Spec.InitContainers[0].Name)
}

func TestBuildReconciler_aSecondReconcileKeepsTheInlineConfigMapAndPod(t *testing.T) {
	c := reconcilerClient(t, inlineBuild(paasv1beta1.BuilderBuildKit))

	require.NoError(t, reconcileBuild(t, c, testBuildName))
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var cms corev1.ConfigMapList
	require.NoError(t, c.List(context.Background(), &cms))
	require.Len(t, cms.Items, 1)
}

func TestBuildReconciler_refusesAnInlineConfigMapThatIsNotOwnedByTheBuild(t *testing.T) {
	squatter := &corev1.ConfigMap{Name: testBuildName + "-src", Namespace: testNS, Data: map[string]string{"f0": "evil"}}
	c := reconcilerClient(t, inlineBuild(paasv1beta1.BuilderBuildKit), squatter)

	err := reconcileBuild(t, c, testBuildName)

	require.Error(t, err)
	var pod corev1.Pod
	getErr := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod)
	require.True(t, apierrors.IsNotFound(getErr), "no Pod may be built from a ConfigMap the Build does not own")
}

func TestBuildReconciler_dropsTheInlineConfigMapOnceTheMaterializeStepHasExited(t *testing.T) {
	// Arrange
	c := reconcilerClient(t, inlineBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, corev1.PodStatus{
		Phase: corev1.PodRunning,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name:  "materialize",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 0}},
		}},
	})

	// Act
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	// Assert: the plaintext copy does not stay in the Namespace as long as the Build is retained
	var cm corev1.ConfigMap
	err := c.Get(context.Background(), inlineConfigMapKey(), &cm)
	require.True(t, apierrors.IsNotFound(err))
}

func TestBuildReconciler_keepsTheInlineConfigMapWhileTheMaterializeStepIsStillRunning(t *testing.T) {
	c := reconcilerClient(t, inlineBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, corev1.PodStatus{Phase: corev1.PodPending})

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var cm corev1.ConfigMap
	require.NoError(t, c.Get(context.Background(), inlineConfigMapKey(), &cm))
}

func TestBuildReconciler_aGitBuildCreatesNoInlineConfigMap(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var cms corev1.ConfigMapList
	require.NoError(t, c.List(context.Background(), &cms))
	require.Empty(t, cms.Items)
}
