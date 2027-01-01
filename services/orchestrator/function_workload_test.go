package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func testFunction() *paasv1beta1.Function {
	return &paasv1beta1.Function{
		Name: "fn-aaaaaaaaaa", Namespace: "env-e1", UID: types.UID("uid-fn"),
		Labels: map[string]string{
			paasv1beta1.LabelProjectID:     "p1",
			paasv1beta1.LabelEnvironmentID: "e1",
		},
		Spec: paasv1beta1.FunctionSpec{
			Name:           "hello",
			Concurrency:    4,
			TimeoutSeconds: 60,
			Scaling:        paasv1beta1.FunctionScaling{MinInstances: 1, MaxInstances: 5},
			Resources: &paasv1beta1.ResourceSpec{
				Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
				Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
			},
		},
	}
}

func testFunctionVersion() *paasv1beta1.FunctionVersion {
	return &paasv1beta1.FunctionVersion{
		Name: "fnv-bbbbbbbbbb", Namespace: "env-e1",
		Spec: paasv1beta1.FunctionVersionSpec{
			FunctionRef: "fn-aaaaaaaaaa",
			BuildRef:    "build-1",
			Container: paasv1beta1.FunctionContainerSpec{
				Command: []string{"/serve"},
				Args:    []string{"--quiet"},
				Env:     []paasv1beta1.EnvVar{{Name: "MODE", Value: "prod"}},
			},
		},
	}
}

func mustNested[T any](t *testing.T, o *unstructured.Unstructured, get func(map[string]any, ...string) (T, bool, error), fields ...string) T {
	t.Helper()
	v, found, err := get(o.Object, fields...)
	require.NoError(t, err)
	require.Truef(t, found, "missing %v", fields)
	return v
}

func TestBuildFunctionConfiguration_pinsTheRevisionNameToTheVersion(t *testing.T) {
	// Arrange
	fn, ver := testFunction(), testFunctionVersion()

	// Act
	c := buildFunctionConfiguration(fn, ver, "registry.example/fn@sha256:abc", "minerva-platform", testGatewayURL, nil)

	// Assert
	require.Equal(t, FunctionConfigurationGVK, c.GroupVersionKind())
	require.Equal(t, "fn-aaaaaaaaaa", c.GetName())
	require.Equal(t, "env-e1", c.GetNamespace())
	require.Equal(t, "fn-aaaaaaaaaa-fnv-bbbbbbbbbb", mustNested(t, c, unstructured.NestedString, "spec", "template", "metadata", "name"))
	require.Equal(t, "fn-aaaaaaaaaa-fnv-bbbbbbbbbb", functionRevisionName(fn, ver))
}

func TestBuildFunctionConfiguration_scalingAndConcurrencyComeFromTheFunction(t *testing.T) {
	c := buildFunctionConfiguration(testFunction(), testFunctionVersion(), "img@sha256:abc", "aud", testGatewayURL, nil)

	ann := mustNested(t, c, unstructured.NestedStringMap, "spec", "template", "metadata", "annotations")
	require.Equal(t, "1", ann["autoscaling.knative.dev/min-scale"])
	require.Equal(t, "5", ann["autoscaling.knative.dev/max-scale"])
	require.Equal(t, int64(4), mustNested(t, c, unstructured.NestedInt64, "spec", "template", "spec", "containerConcurrency"))
	require.Equal(t, int64(60), mustNested(t, c, unstructured.NestedInt64, "spec", "template", "spec", "timeoutSeconds"))
}

// The ServiceAccount itself carries automountServiceAccountToken=false, so the
// Knative PodSpec (which gates that field behind a feature flag) need not.
func TestBuildFunctionConfiguration_isolatesThePodLikeAnApplication(t *testing.T) {
	c := buildFunctionConfiguration(testFunction(), testFunctionVersion(), "img@sha256:abc", "aud", testGatewayURL, nil)

	podSpec := mustNested(t, c, unstructured.NestedMap, "spec", "template", "spec")
	require.Equal(t, "gvisor", podSpec["runtimeClassName"])
	require.Equal(t, "fn-aaaaaaaaaa", podSpec["serviceAccountName"])
	sc := podSpec["securityContext"].(map[string]any)
	require.Equal(t, int64(functionRunAsUser), sc["runAsUser"])
}

func TestBuildFunctionConfiguration_mountsOnlyTheProjectedWorkloadToken(t *testing.T) {
	c := buildFunctionConfiguration(testFunction(), testFunctionVersion(), "img@sha256:abc", "minerva-platform", testGatewayURL, nil)

	vols := mustNested(t, c, unstructured.NestedSlice, "spec", "template", "spec", "volumes")
	require.Len(t, vols, 1)
	vol := vols[0].(map[string]any)
	require.Equal(t, workloadTokenVolume, vol["name"])
	src := vol["projected"].(map[string]any)["sources"].([]any)[0].(map[string]any)["serviceAccountToken"].(map[string]any)
	require.Equal(t, "minerva-platform", src["audience"])
	require.Equal(t, workloadTokenFile, src["path"])

	containers := mustNested(t, c, unstructured.NestedSlice, "spec", "template", "spec", "containers")
	mounts := containers[0].(map[string]any)["volumeMounts"].([]any)
	require.Equal(t, workloadTokenMountPath, mounts[0].(map[string]any)["mountPath"])
}

func TestBuildFunctionConfiguration_containerCarriesImageCommandEnvAndResources(t *testing.T) {
	c := buildFunctionConfiguration(testFunction(), testFunctionVersion(), "registry.example/fn@sha256:abc", "aud", testGatewayURL, nil)

	containers := mustNested(t, c, unstructured.NestedSlice, "spec", "template", "spec", "containers")
	require.Len(t, containers, 1)
	ct := containers[0].(map[string]any)
	require.Equal(t, "registry.example/fn@sha256:abc", ct["image"])
	require.Equal(t, []any{"/serve"}, ct["command"])
	require.Equal(t, []any{"--quiet"}, ct["args"])
	require.Contains(t, ct["env"], map[string]any{"name": "MODE", "value": "prod"})
	res := ct["resources"].(map[string]any)
	require.Equal(t, "100m", res["requests"].(map[string]any)["cpu"])
	require.Equal(t, "256Mi", res["limits"].(map[string]any)["memory"])
	_, hasPorts := ct["ports"]
	require.False(t, hasPorts, "Knative sets PORT and probes the socket itself")
}

func TestBuildFunctionConfiguration_labelsPodsForObservabilityAndOwnsTheConfiguration(t *testing.T) {
	fn := testFunction()
	c := buildFunctionConfiguration(fn, testFunctionVersion(), "img@sha256:abc", "aud", testGatewayURL, nil)

	podLabels := mustNested(t, c, unstructured.NestedStringMap, "spec", "template", "metadata", "labels")
	require.Equal(t, paasv1beta1.WorkloadKindFunction, podLabels[paasv1beta1.LabelWorkloadKind])
	require.Equal(t, "fn-aaaaaaaaaa", podLabels[paasv1beta1.LabelWorkloadID])
	require.Equal(t, "fn-aaaaaaaaaa", podLabels[paasv1beta1.LabelFunctionID])
	require.Equal(t, "p1", podLabels[paasv1beta1.LabelProjectID])
	owners := c.GetOwnerReferences()
	require.Len(t, owners, 1)
	require.Equal(t, "Function", owners[0].Kind)
	require.Equal(t, types.UID("uid-fn"), owners[0].UID)
}

func TestBuildFunctionConfiguration_pinnedConfigRevisionFeedsEnv(t *testing.T) {
	cfg := &paasv1beta1.ConfigRevision{Spec: paasv1beta1.ConfigRevisionSpec{
		Data: map[string]string{"A": "1", "MODE": "from-config"}, SecretName: "secret-1",
	}}

	c := buildFunctionConfiguration(testFunction(), testFunctionVersion(), "img@sha256:abc", "aud", testGatewayURL, cfg)

	ct := mustNested(t, c, unstructured.NestedSlice, "spec", "template", "spec", "containers")[0].(map[string]any)
	env := ct["env"].([]any)
	require.Contains(t, env, map[string]any{"name": "A", "value": "1"})
	require.NotContains(t, env, map[string]any{"name": "MODE", "value": "from-config"}, "the Version's literal wins")
	require.Contains(t, env, map[string]any{"name": "MODE", "value": "prod"})
	require.Equal(t, "secret-1", ct["envFrom"].([]any)[0].(map[string]any)["secretRef"].(map[string]any)["name"])
}

func TestBuildFunctionConfiguration_injectsThePlatformEnvironment(t *testing.T) {
	c := buildFunctionConfiguration(testFunction(), testFunctionVersion(), "img@sha256:abc", "aud", testGatewayURL, nil)

	ct := mustNested(t, c, unstructured.NestedSlice, "spec", "template", "spec", "containers")[0].(map[string]any)
	env := ct["env"].([]any)
	require.Contains(t, env, map[string]any{"name": "MINERVA_API_URL", "value": testGatewayURL})
	require.Contains(t, env, map[string]any{"name": "MINERVA_PROJECT_ID", "value": "p1"})
	require.Contains(t, env, map[string]any{"name": "MINERVA_ENVIRONMENT_ID", "value": "e1"})
}
