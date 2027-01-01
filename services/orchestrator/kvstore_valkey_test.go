package orchestrator

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func testKVStore(mutate func(*paasv1beta1.KVStore)) *paasv1beta1.KVStore {
	kv := &paasv1beta1.KVStore{
		ObjectMeta: metav1.ObjectMeta{
			Name: "kv-abcdefghij", Namespace: "env-e1", UID: "uid-1", Generation: 1,
			Labels: map[string]string{paasv1beta1.LabelProjectID: "p1", paasv1beta1.LabelEnvironmentID: "e1"},
		},
		Spec: paasv1beta1.KVStoreSpec{
			Name: "sessions", DisplayName: "Sessions", Plan: paasv1beta1.KVPlanSmall,
			EvictionPolicy: paasv1beta1.KVEvictionAllKeysLRU, Persistence: paasv1beta1.KVPersistenceNone,
		},
	}
	if mutate != nil {
		mutate(kv)
	}
	return kv
}

func TestBuildValkey_mapsEachPlanToItsMaxmemoryAndResources(t *testing.T) {
	cases := []struct {
		plan      paasv1beta1.KVPlan
		maxmemory string
		memory    string
	}{
		{paasv1beta1.KVPlanNano, "64mb", "128Mi"},
		{paasv1beta1.KVPlanSmall, "256mb", "384Mi"},
		{paasv1beta1.KVPlanMedium, "1024mb", "1536Mi"},
	}
	for _, tc := range cases {
		t.Run(string(tc.plan), func(t *testing.T) {
			// Arrange
			kv := testKVStore(func(k *paasv1beta1.KVStore) { k.Spec.Plan = tc.plan })

			// Act
			dep, err := buildValkey(kv, Config{})

			// Assert
			require.NoError(t, err)
			c := dep.Spec.Template.Spec.Containers[0]
			require.Contains(t, c.Args, tc.maxmemory)
			require.Equal(t, tc.memory, c.Resources.Limits.Memory().String())
			require.Equal(t, tc.memory, c.Resources.Requests.Memory().String(), "memory is request = limit")
			require.False(t, c.Resources.Limits.Cpu().IsZero(), "an explicit CPU limit keeps the LimitRange default off")
		})
	}
}

func TestBuildValkey_rejectsAnUnknownPlan(t *testing.T) {
	_, err := buildValkey(testKVStore(func(k *paasv1beta1.KVStore) { k.Spec.Plan = "kv.huge" }), Config{})

	require.Error(t, err)
}

func TestBuildValkey_startsValkeyWithoutPersistenceAndWithTLSOnly(t *testing.T) {
	// Act
	dep, err := buildValkey(testKVStore(nil), Config{})

	// Assert
	require.NoError(t, err)
	args := dep.Spec.Template.Spec.Containers[0].Args
	require.Equal(t, "valkey-server", args[0])
	for _, pair := range [][2]string{
		{"--save", ""}, {"--appendonly", "no"}, {"--port", "0"}, {"--tls-port", "6379"},
		{"--maxmemory-policy", "allkeys-lru"}, {"--aclfile", kvACLPath}, {"--tls-auth-clients", "no"},
	} {
		require.Contains(t, argPairs(args), pair, pair[0])
	}
}

func TestBuildValkey_passesTheEvictionPolicyThrough(t *testing.T) {
	dep, err := buildValkey(testKVStore(func(k *paasv1beta1.KVStore) { k.Spec.EvictionPolicy = paasv1beta1.KVEvictionNoEviction }), Config{})

	require.NoError(t, err)
	require.Contains(t, argPairs(dep.Spec.Template.Spec.Containers[0].Args), [2]string{"--maxmemory-policy", "noeviction"})
}

func TestBuildValkey_replicasFollowSuspendedAndTheStrategyIsRecreate(t *testing.T) {
	for _, suspended := range []bool{false, true} {
		dep, err := buildValkey(testKVStore(func(k *paasv1beta1.KVStore) { k.Spec.Suspended = suspended }), Config{})

		require.NoError(t, err)
		want := int32(1)
		if suspended {
			want = 0
		}
		require.Equal(t, want, *dep.Spec.Replicas)
		require.Equal(t, "Recreate", string(dep.Spec.Strategy.Type))
	}
}

func TestBuildValkey_podMeetsPSSRestricted(t *testing.T) {
	// Act
	dep, _ := buildValkey(testKVStore(nil), Config{})

	// Assert
	pod := dep.Spec.Template.Spec
	require.True(t, *pod.SecurityContext.RunAsNonRoot)
	require.Equal(t, int64(kvUserID), *pod.SecurityContext.RunAsUser, "the image runs as root unless told otherwise (spike C5)")
	require.Equal(t, int64(kvUserID), *pod.SecurityContext.FSGroup)
	require.Equal(t, corev1.SeccompProfileTypeRuntimeDefault, pod.SecurityContext.SeccompProfile.Type)
	sc := pod.Containers[0].SecurityContext
	require.False(t, *sc.AllowPrivilegeEscalation)
	require.True(t, *sc.ReadOnlyRootFilesystem)
	require.Equal(t, []corev1.Capability{"ALL"}, sc.Capabilities.Drop)
	require.Nil(t, pod.RuntimeClassName, "Decision 13: no gVisor")
	var data *corev1.Volume
	for i := range pod.Volumes {
		if pod.Volumes[i].Name == "data" {
			data = &pod.Volumes[i]
		}
	}
	require.NotNil(t, data)
	require.NotNil(t, data.EmptyDir)
	require.NotNil(t, data.EmptyDir.SizeLimit)
}

func TestBuildValkey_labelsThePodsAndUsesTheConfiguredImage(t *testing.T) {
	// Act
	dep, _ := buildValkey(testKVStore(nil), Config{KVImage: "registry.example/valkey@sha256:abc"})

	// Assert
	labels := dep.Spec.Template.Labels
	require.Equal(t, paasv1beta1.WorkloadKindKV, labels[paasv1beta1.LabelWorkloadKind])
	require.Equal(t, "kv-abcdefghij", labels[paasv1beta1.LabelKVID])
	require.Equal(t, "p1", labels[paasv1beta1.LabelProjectID])
	require.Equal(t, "registry.example/valkey@sha256:abc", dep.Spec.Template.Spec.Containers[0].Image)
	require.Equal(t, DefaultKVImage, mustImage(t, Config{}))
}

func mustImage(t *testing.T, cfg Config) string {
	t.Helper()
	dep, err := buildValkey(testKVStore(nil), cfg)
	require.NoError(t, err)
	return dep.Spec.Template.Spec.Containers[0].Image
}

func TestBuildValkeyService_isNamedAfterTheSpecAndSelectsThePod(t *testing.T) {
	// Act
	svc := buildValkeyService(testKVStore(nil))

	// Assert
	require.Equal(t, "sessions", svc.Name)
	require.Equal(t, int32(6379), svc.Spec.Ports[0].Port)
	require.Equal(t, "kv-abcdefghij", svc.Spec.Selector[paasv1beta1.LabelKVID])
}

func TestKVQuota_countsSuspendedStoresInFull(t *testing.T) {
	// Arrange
	hard := corev1.ResourceList{}
	stopped := testKVStore(func(k *paasv1beta1.KVStore) { k.Spec.Suspended = true })

	// Act
	addKVQuota(hard, []paasv1beta1.KVStore{*stopped, *testKVStore(nil)})

	// Assert
	pods := hard[corev1.ResourcePods]
	mem := hard[corev1.ResourceLimitsMemory]
	require.Equal(t, int64(2), pods.Value())
	require.Equal(t, "768Mi", mem.String())
}

func argPairs(args []string) [][2]string {
	var out [][2]string
	for i := 0; i+1 < len(args); i++ {
		if len(args[i]) > 2 && args[i][:2] == "--" {
			out = append(out, [2]string{args[i], args[i+1]})
		}
	}
	return out
}

func TestBuildValkey_aCredentialsGenerationBumpChangesThePodTemplate(t *testing.T) {
	// Arrange
	before := testKVStore(nil)
	after := testKVStore(func(k *paasv1beta1.KVStore) { k.Spec.CredentialsGeneration = 3 })

	// Act
	depBefore, err := buildValkey(before, Config{})
	require.NoError(t, err)
	depAfter, err := buildValkey(after, Config{})
	require.NoError(t, err)

	// Assert: the Pod only re-reads its mounted ACL file when it restarts, so the template must differ.
	require.Empty(t, depBefore.Spec.Template.Annotations)
	require.Equal(t, "3", depAfter.Spec.Template.Annotations[paasv1beta1.AnnotationKVCredentialsGeneration])
	require.NotEqual(t, desiredHash(depBefore.Spec), desiredHash(depAfter.Spec))
}
