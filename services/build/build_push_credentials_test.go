package build_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

type pushTokenCall struct{ projectID, repository string }

type fakePushTokens struct {
	token string
	err   error
	calls []pushTokenCall
}

func (f *fakePushTokens) IssuePushToken(_ context.Context, projectID, repository string) (string, error) {
	f.calls = append(f.calls, pushTokenCall{projectID, repository})
	return f.token, f.err
}

func reconcileWithTokens(t *testing.T, c client.Client, tokens build.PushTokenIssuer) error {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), PushTokens: tokens}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	return err
}

func getPushSecret(c client.Client) (*corev1.Secret, error) {
	var s corev1.Secret
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: build.PushCredentialsSecretName(testBuildName)}, &s)
	return &s, err
}

// initStatuses marks the first len(exitCodes) init containers as terminated
// with the given exit codes and the Pod as Running.
func initStatuses(t *testing.T, c client.Client, exitCodes ...int32) {
	t.Helper()
	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	statuses := make([]corev1.ContainerStatus, 0, len(exitCodes))
	for i, code := range exitCodes {
		statuses = append(statuses, corev1.ContainerStatus{
			Name:  pod.Spec.InitContainers[i].Name,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code}},
		})
	}
	pod.Status = corev1.PodStatus{Phase: corev1.PodRunning, InitContainerStatuses: statuses}
	require.NoError(t, c.Status().Update(context.Background(), &pod))
}

func allInitSucceeded(t *testing.T, c client.Client) {
	t.Helper()
	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	initStatuses(t, c, make([]int32, len(pod.Spec.InitContainers))...)
}

func TestBuildReconciler_issuesNoPushTokenWhileTheBuildStepStillRuns(t *testing.T) {
	tokens := &fakePushTokens{token: "tok"}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	initStatuses(t, c, 0) // clone done, build step not yet

	require.NoError(t, reconcileWithTokens(t, c, tokens))

	require.Empty(t, tokens.calls, "tenant code must never run while a push credential exists")
	_, err := getPushSecret(c)
	require.True(t, apierrors.IsNotFound(err))
}

func TestBuildReconciler_issuesNoPushTokenWhenABuildStepFailed(t *testing.T) {
	tokens := &fakePushTokens{token: "tok"}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	initStatuses(t, c, 0, 1)

	require.NoError(t, reconcileWithTokens(t, c, tokens))

	require.Empty(t, tokens.calls)
}

func TestBuildReconciler_issuesOwnedPushSecretScopedToTheBuildRepositoryOnceBuildStepsFinish(t *testing.T) {
	tokens := &fakePushTokens{token: "tok-123"}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)

	require.NoError(t, reconcileWithTokens(t, c, tokens))

	require.Equal(t, []pushTokenCall{{projectID: testProject, repository: "web"}}, tokens.calls)
	secret, err := getPushSecret(c)
	require.NoError(t, err)
	var cfg struct {
		Auths map[string]struct {
			RegistryToken string `json:"registrytoken"`
		} `json:"auths"`
	}
	require.NoError(t, json.Unmarshal(secret.Data["config.json"], &cfg))
	require.Equal(t, "tok-123", cfg.Auths["registry.example.test"].RegistryToken)
	require.Len(t, secret.OwnerReferences, 1)
	require.Equal(t, "Build", secret.OwnerReferences[0].Kind)
}

func TestBuildReconciler_doesNotReissuePushTokenOnceTheSecretExists(t *testing.T) {
	tokens := &fakePushTokens{token: "tok"}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)

	require.NoError(t, reconcileWithTokens(t, c, tokens))
	require.NoError(t, reconcileWithTokens(t, c, tokens))

	require.Len(t, tokens.calls, 1)
}

// The kubelet shows a Secret created after the Pod started only at its next
// periodic sync; updating the Pod makes it sync at once.
func TestBuildReconciler_annotatesThePodOnceThePushSecretExists(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	tokens := &fakePushTokens{token: "tok"}
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	require.NotContains(t, buildPod(t, c).Annotations, build.AnnotationPushCredentialsIssued)
	allInitSucceeded(t, c)

	require.NoError(t, reconcileWithTokens(t, c, tokens))

	require.Equal(t, "true", buildPod(t, c).Annotations[build.AnnotationPushCredentialsIssued])
}

func TestBuildReconciler_annotatesThePodWhenAnEarlierAttemptOnlyCreatedTheSecret(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	tokens := &fakePushTokens{token: "tok"}
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	pod := buildPod(t, c)
	delete(pod.Annotations, build.AnnotationPushCredentialsIssued)
	require.NoError(t, c.Update(context.Background(), pod))

	require.NoError(t, reconcileWithTokens(t, c, tokens))

	require.Contains(t, buildPod(t, c).Annotations, build.AnnotationPushCredentialsIssued)
	require.Len(t, tokens.calls, 1)
}

func TestBuildReconciler_pushTokenFailureRetriesWithoutFailingTheBuild(t *testing.T) {
	tokens := &fakePushTokens{err: errors.New("registry-admin unavailable")}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)

	err := reconcileWithTokens(t, c, tokens)

	require.Error(t, err, "an error requeues with backoff")
	require.NotEqual(t, paasv1beta1.BuildPhaseFailed, getBuild(t, c).Status.Phase)
	_, getErr := getPushSecret(c)
	require.True(t, apierrors.IsNotFound(getErr))
}

func TestBuildReconciler_withoutPushTokenIssuerCreatesNoSecret(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	allInitSucceeded(t, c)

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	_, err := getPushSecret(c)
	require.True(t, apierrors.IsNotFound(err))
}

func withPushCredentials() build.ReconcilerConfig {
	cfg := reconcilerConfig()
	cfg.PushCredentials = true
	return cfg
}

func TestNewPod_withoutPushCredentialsDoesNotWaitForThem(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), reconcilerConfig())
	require.NoError(t, err)

	push := containerByName(t, pod.Spec.Containers, "push")

	require.NotContains(t, push.Command[len(push.Command)-1], "until", "no issuer means nobody will ever create the Secret")
	require.Empty(t, push.Env)
}

func TestBuildReconciler_podCarriesCredentialWaitOnlyWhenAnIssuerIsConfigured(t *testing.T) {
	withIssuer := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, withIssuer, &fakePushTokens{token: "t"}))
	without := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, without, testBuildName))

	require.Contains(t, buildPod(t, withIssuer).Spec.Containers[0].Command[2], "until")
	require.NotContains(t, buildPod(t, without).Spec.Containers[0].Command[2], "until")
}

func buildPod(t *testing.T, c client.Client) *corev1.Pod {
	t.Helper()
	var pod corev1.Pod
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod))
	return &pod
}

func TestBuildReconciler_failsTheBuildWhenThePublisherRoleIsMissing(t *testing.T) {
	tokens := &fakePushTokens{err: fmt.Errorf("%w: repository x", build.ErrPushNotGranted)}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)

	require.NoError(t, reconcileWithTokens(t, c, tokens), "a permanent refusal must not retry forever")

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
	require.NotNil(t, cond)
	require.Equal(t, "PushNotGranted", cond.Reason)
	var pods corev1.PodList
	require.NoError(t, c.List(context.Background(), &pods))
	require.Empty(t, pods.Items, "the waiting push container is stopped")
}

func TestBuildReconciler_dropsAStalePushSecretBeforeRecreatingThePod(t *testing.T) {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	stale := &corev1.Secret{
		Name: build.PushCredentialsSecretName(testBuildName), Namespace: testNS,
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: paasv1beta1.GroupVersion.String(), Kind: "Build", Name: testBuildName, Controller: new(true),
		}}}
	c := reconcilerClient(t, b, stale)

	require.NoError(t, reconcileWithTokens(t, c, &fakePushTokens{token: "t"}))

	_, err := getPushSecret(c)
	require.True(t, apierrors.IsNotFound(err), "an old token must not satisfy the new Pod's wait loop")
}

func TestBuildReconciler_refusesAPushSecretTheBuildDoesNotOwn(t *testing.T) {
	tokens := &fakePushTokens{token: "t"}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)
	foreign := &corev1.Secret{
		Name: build.PushCredentialsSecretName(testBuildName), Namespace: testNS,
		Data: map[string][]byte{"config.json": []byte(`{"auths":{}}`)},
	}
	require.NoError(t, c.Create(context.Background(), foreign))

	require.Error(t, reconcileWithTokens(t, c, tokens))
}

func TestRegistryTokenClient_nilReceiverFailsInsteadOfPanicking(t *testing.T) {
	var c *build.RegistryTokenClient

	_, err := c.IssuePushToken(context.Background(), tokenProject, "web")

	require.Error(t, err)
}

func TestNewPod_mountsAnOptionalCredentialsSecretIntoThePushContainerOnly(t *testing.T) {
	for _, builder := range []paasv1beta1.Builder{paasv1beta1.BuilderBuildKit, paasv1beta1.BuilderBuildpacks} {
		pod, err := build.NewPod(gitBuild(builder), withPushCredentials())
		require.NoError(t, err)

		var secretVolumes []corev1.Volume
		for _, v := range pod.Spec.Volumes {
			if v.Secret != nil {
				secretVolumes = append(secretVolumes, v)
			}
		}
		require.Len(t, secretVolumes, 1)
		vol := secretVolumes[0]
		require.Equal(t, build.PushCredentialsSecretName(testBuildName), vol.Secret.SecretName)
		require.NotNil(t, vol.Secret.Optional)
		require.True(t, *vol.Secret.Optional, "the Secret appears only after the build steps finish")

		push := containerByName(t, pod.Spec.Containers, "push")
		var mounted bool
		for _, m := range push.VolumeMounts {
			if m.Name == vol.Name {
				mounted = true
				require.True(t, m.ReadOnly)
			}
		}
		require.True(t, mounted)
		for _, init := range pod.Spec.InitContainers {
			for _, m := range init.VolumeMounts {
				require.NotEqual(t, vol.Name, m.Name, "init container %s must not see the push credential", init.Name)
			}
		}
	}
}

func TestNewPod_pushWaitsForCredentialsBeforePushing(t *testing.T) {
	pod, err := build.NewPod(gitBuild(paasv1beta1.BuilderBuildKit), withPushCredentials())
	require.NoError(t, err)

	push := containerByName(t, pod.Spec.Containers, "push")

	var dockerConfig string
	for _, e := range push.Env {
		if e.Name == "DOCKER_CONFIG" {
			dockerConfig = e.Value
		}
	}
	require.NotEmpty(t, dockerConfig, "crane reads registry auth from DOCKER_CONFIG/config.json")
	script := push.Command[len(push.Command)-1]
	require.Contains(t, script, "$DOCKER_CONFIG/config.json")
	require.Contains(t, script, "crane push")
}

func TestBuildReconciler_leavesAForeignSecretOfTheSameNameUntouchedWhenCreatingThePod(t *testing.T) {
	foreign := &corev1.Secret{Name: build.PushCredentialsSecretName(testBuildName), Namespace: testNS}
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit), foreign)

	require.NoError(t, reconcileWithTokens(t, c, &fakePushTokens{token: "t"}))

	_, err := getPushSecret(c)
	require.NoError(t, err)
}

func TestBuildReconciler_buildWithoutApplicationRefPushesAndRecordsDigest(t *testing.T) {
	// Arrange: only destination.repository is set; no applicationRef (ADR-0073).
	tokens := &fakePushTokens{token: "tok"}
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	require.Empty(t, b.Spec.ApplicationRef)
	c := reconcilerClient(t, b)
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	allInitSucceeded(t, c)

	// Act: credentials are issued after the init containers, then push finishes.
	require.NoError(t, reconcileWithTokens(t, c, tokens))
	ref := "registry.example.test/" + testProject + "/web@" + digest
	setPodStatus(t, c, pushTerminated(ref+"\n"))
	require.NoError(t, reconcileWithTokens(t, c, tokens))

	// Assert
	require.Equal(t, []pushTokenCall{{testProject, "web"}}, tokens.calls)
	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseSucceeded, got.Status.Phase)
	require.Equal(t, ref, got.Status.ImageRef)
}
