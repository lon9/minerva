package devcluster

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/kvsecret"
	"github.com/lon9/minerva/services/config"
	"github.com/lon9/minerva/services/kv"
	"github.com/lon9/minerva/services/orchestrator"
)

// A ConfigRevision with kv_refs is accepted by the real CRD schema, refuses a KVStore that is not
// in the Environment, and a workload Pod that receives the values the way buildEnv hands them out
// (secretKeyRef on the KVStore's connection Secret) reads and writes the store over TLS.
func TestKV_ConfigRefsReachAWorkloadPodThroughSecretKeyRefs(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	c := connectCluster(t)
	c.requireKVInfra(ctx, t)
	projectID, environmentID := c.environmentIDs(ctx, t)
	namespace := paasv1beta1.NamespaceName(environmentID)
	svc := kv.NewService(c.ctrl, echoDirectory{})
	configs := config.NewService(c.ctrl, echoDirectory{}, nil)

	// Arrange: a ready KVStore.
	created, err := svc.CreateKVStore(ctx, kv.CreateInput{ProjectID: projectID, EnvironmentID: environmentID, Name: "refs", Plan: paasv1beta1.KVPlanNano})
	require.NoError(t, err)
	key := client.ObjectKeyFromObject(created)
	t.Cleanup(func() {
		bg := context.Background()
		_ = svc.DeleteKVStore(bg, projectID, environmentID, created.Name)
		rec := &orchestrator.KVStoreReconciler{Client: c.ctrl, Config: c.kvConfig()}
		require.Eventually(t, func() bool {
			_, _ = rec.Reconcile(bg, ctrl.Request{NamespacedName: key})
			return apierrors.IsNotFound(c.ctrl.Get(bg, key, &paasv1beta1.KVStore{}))
		}, 2*time.Minute, kvPoll)
	})
	c.driveKV(ctx, t, namespace, key, func(k *paasv1beta1.KVStore) bool {
		return k.Status.Phase == paasv1beta1.KVPhaseReady && k.Status.ObservedGeneration == k.Generation
	})

	// Act: a revision for a KVStore that does not exist is refused; one for this store is stored.
	_, missingErr := configs.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ConfigName: "app",
		KVRefs: []paasv1beta1.KVRef{{Name: "REDIS_URL", KVID: "kv-0000000009", Key: paasv1beta1.KVKeyURI}},
	})
	rev, err := configs.CreateConfigRevision(ctx, config.CreateInput{
		ProjectID: projectID, EnvironmentID: environmentID, ConfigName: "app",
		KVRefs: []paasv1beta1.KVRef{
			{Name: "REDIS_URL", KVID: created.Name, Key: paasv1beta1.KVKeyURI},
			{Name: "REDIS_CA", KVID: created.Name, Key: paasv1beta1.KVKeyCACert},
		},
	})

	// Assert
	require.ErrorIs(t, missingErr, config.ErrInvalidArgument)
	require.NoError(t, err)
	var stored paasv1beta1.ConfigRevision
	require.NoError(t, c.ctrl.Get(ctx, client.ObjectKeyFromObject(rev), &stored))
	require.Len(t, stored.Spec.KVRefs, 2, "the real CRD keeps both refs")
	referers, err := svc.ReferencingConfigRevisions(ctx, projectID, environmentID, created.Name)
	require.NoError(t, err)
	require.Equal(t, []string{rev.Name}, referers)

	// A Pod gets the values the way the Orchestrator's buildEnv hands them out.
	envRef := func(ref paasv1beta1.KVRef) corev1.EnvVar {
		return corev1.EnvVar{Name: ref.Name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			Name: paasv1beta1.KVConnSecretName(ref.KVID), Key: string(ref.Key),
		}}}
	}
	var env []corev1.EnvVar
	for _, ref := range stored.Spec.KVRefs {
		env = append(env, envRef(ref))
	}
	const script = `printf '%s' "$REDIS_CA" > /tmp/ca.crt
for i in $(seq 1 30); do
  valkey-cli -u "$REDIS_URL" --tls --cacert /tmp/ca.crt --no-auth-warning SET greeting world >/dev/null &&
  valkey-cli -u "$REDIS_URL" --tls --cacert /tmp/ca.crt --no-auth-warning GET greeting && exit 0
  sleep 2
done
exit 1`
	pod := kvClientPod("kv-client", namespace, script, env)
	phase, logs := c.runToCompletion(ctx, t, pod)
	require.Equal(t, corev1.PodSucceeded, phase, "client output: %s", logs)
	require.Contains(t, logs, "world", "the Pod wrote and read a key over TLS with the injected URI and CA")

	// Control: a Pod of the same Environment does reach the port (the default user is off, so the
	// server answers NOAUTH). Otherwise "unreachable" below could be a broken probe.
	probeScript := `timeout 15 valkey-cli -h ` + kvsecret.Store{ID: created.Name, Name: "refs", Namespace: namespace}.Host() + ` --tls --insecure PING; echo "exit=$?"`
	_, insiderLogs := c.runToCompletion(ctx, t, kvClientPod("kv-insider", namespace, probeScript, nil))
	require.Contains(t, insiderLogs, "NOAUTH", "the probe must reach the store from inside the Environment")

	// Another Environment's Pod cannot even reach the port: the store's NetworkPolicy admits only
	// its own Environment (ADR-0154). Without it the server would answer NOAUTH or PONG.
	_, otherEnvironmentID := c.environmentIDs(ctx, t)
	otherNamespace := paasv1beta1.NamespaceName(otherEnvironmentID)
	_, probeLogs := c.runToCompletion(ctx, t, kvClientPod("kv-outsider", otherNamespace, probeScript, nil))
	require.Contains(t, probeLogs, "exit=", "the probe must have run to the end")
	require.NotContains(t, probeLogs, "NOAUTH", "the store answered a Pod of another Environment")
	require.NotContains(t, probeLogs, "PONG")
	require.NotContains(t, probeLogs, "exit=0")
}

// kvClientPod is a restricted workload Pod running script with the Valkey image's valkey-cli.
// Environment Namespaces admit only gVisor, non-root Pods (ADR-0081).
func kvClientPod(name, namespace, script string, env []corev1.EnvVar) *corev1.Pod {
	runtimeClass, no, yes, user := "gvisor", false, true, int64(999)
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: corev1.PodSpec{
			RestartPolicy:    corev1.RestartPolicyNever,
			RuntimeClassName: &runtimeClass,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: &yes, RunAsUser: &user,
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
			},
			Containers: []corev1.Container{{
				Name: "client", Image: orchestrator.DefaultKVImage, Command: []string{"sh", "-c", script}, Env: env,
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
		},
	}
}

// runToCompletion creates pod, waits for it to succeed or fail and returns its phase and logs.
func (c *cluster) runToCompletion(ctx context.Context, t *testing.T, pod *corev1.Pod) (corev1.PodPhase, string) {
	t.Helper()
	require.NoError(t, c.ctrl.Create(ctx, pod))
	t.Cleanup(func() { _ = c.ctrl.Delete(context.Background(), pod) })
	require.Eventually(t, func() bool {
		if err := c.ctrl.Get(ctx, client.ObjectKeyFromObject(pod), pod); err != nil {
			return false
		}
		return pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed
	}, 3*time.Minute, kvPoll, "pod %s never finished", pod.Name)
	logs, err := c.typed.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{}).DoRaw(ctx)
	require.NoError(t, err)
	return pod.Status.Phase, string(logs)
}
