package build_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	testCredentialID     = "gcr-aaaaaaaaaa"
	testCredentialSecret = "gcr-aaaaaaaaaa-values"
	commitSHA            = "0f8ec446955bf272849a40f17f55dc363878c185"
)

func credentialObjects(credentialType paasv1beta1.GitCredentialType, host string, data map[string][]byte) []client.Object {
	return []client.Object{
		&paasv1beta1.GitCredential{
			Name: testCredentialID, Namespace: testNS,
			Spec: paasv1beta1.GitCredentialSpec{DisplayName: "cred", Type: credentialType, Host: host, SecretRef: testCredentialSecret},
		},
		&corev1.Secret{Name: testCredentialSecret, Namespace: testNS, Data: data},
	}
}

func httpsValues() map[string][]byte {
	return map[string][]byte{"username": []byte("alice"), "token": []byte("s3cret"), "unrelated": []byte("must-not-be-copied")}
}

func sshValues() map[string][]byte {
	return map[string][]byte{"ssh-privatekey": []byte("KEY"), "known_hosts": []byte("host ssh-ed25519 AAAA"), "unrelated": []byte("must-not-be-copied")}
}

func buildWithCredential(url string) *paasv1beta1.Build {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Spec.Source.Git.URL = url
	b.Spec.Source.Git.CredentialRef = testCredentialID
	return b
}

func getPod(t *testing.T, c client.Client) (corev1.Pod, bool) {
	t.Helper()
	var pod corev1.Pod
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &pod)
	if apierrors.IsNotFound(err) {
		return pod, false
	}
	require.NoError(t, err)
	return pod, true
}

func failureReason(t *testing.T, c client.Client) string {
	t.Helper()
	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	cond := apimeta.FindStatusCondition(got.Status.Conditions, paasv1beta1.ConditionBuildSucceeded)
	require.NotNil(t, cond)
	return cond.Reason
}

func TestBuildReconciler_copiesAnHTTPSCredentialIntoABuildOwnedSecretAndMountsItInClone(t *testing.T) {
	// Arrange
	objs := append(credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues()),
		buildWithCredential("https://git.example.test/acme/web.git"))
	c := reconcilerClient(t, objs...)

	// Act
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	// Assert: a temporary Secret owned by the Build, holding only the credential's keys
	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-git"}, &secret))
	require.Equal(t, map[string][]byte{"username": []byte("alice"), "token": []byte("s3cret")}, secret.Data)
	require.Len(t, secret.OwnerReferences, 1)
	require.Equal(t, "Build", secret.OwnerReferences[0].Kind)
	require.Equal(t, testBuildName, secret.OwnerReferences[0].Name)
	// Assert: the Pod mounts it into clone only
	pod, ok := getPod(t, c)
	require.True(t, ok)
	for _, ctr := range append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...) {
		mounted := false
		for _, m := range ctr.VolumeMounts {
			mounted = mounted || m.Name == "git-credentials"
		}
		require.Equal(t, ctr.Name == "clone", mounted, ctr.Name)
	}
	// Assert: the original credential Secret is never mounted into a tenant-reachable Pod
	for _, v := range pod.Spec.Volumes {
		if v.Secret != nil {
			require.Equal(t, testBuildName+"-git", v.Secret.SecretName)
		}
	}
}

func TestBuildReconciler_copiesAnSSHCredentialForAnSSHURL(t *testing.T) {
	objs := append(credentialObjects(paasv1beta1.GitCredentialSSHKey, "git.example.test", sshValues()),
		buildWithCredential("ssh://git@git.example.test/acme/web.git"))
	c := reconcilerClient(t, objs...)

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-git"}, &secret))
	require.Equal(t, map[string][]byte{"ssh-privatekey": []byte("KEY"), "known_hosts": []byte("host ssh-ed25519 AAAA")}, secret.Data)
	_, ok := getPod(t, c)
	require.True(t, ok)
}

func TestBuildReconciler_aSecondReconcileKeepsTheSameSecretAndPod(t *testing.T) {
	objs := append(credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues()),
		buildWithCredential("https://git.example.test/acme/web.git"))
	c := reconcilerClient(t, objs...)

	require.NoError(t, reconcileBuild(t, c, testBuildName))
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var secrets corev1.SecretList
	require.NoError(t, c.List(context.Background(), &secrets, client.InNamespace(testNS)))
	require.Len(t, secrets.Items, 2, "the credential's own Secret and one build copy")
}

func TestBuildReconciler_failsTheBuildWhenTheCredentialCannotBeUsed(t *testing.T) {
	cases := map[string]struct {
		objs   func() []client.Object
		url    string
		reason string
	}{
		"no such GitCredential": {
			objs:   func() []client.Object { return nil },
			url:    "https://git.example.test/acme/web.git",
			reason: "GitCredentialNotFound",
		},
		"credential secret is missing": {
			objs: func() []client.Object {
				return credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues())[:1]
			},
			url:    "https://git.example.test/acme/web.git",
			reason: "GitCredentialInvalid",
		},
		"url points at another host than the credential names": {
			objs: func() []client.Object {
				return credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues())
			},
			url:    "https://evil.example.net/acme/web.git",
			reason: "GitCredentialInvalid",
		},
		"https credential without a token": {
			objs: func() []client.Object {
				return credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", map[string][]byte{"username": []byte("a")})
			},
			url:    "https://git.example.test/acme/web.git",
			reason: "GitCredentialInvalid",
		},
		"ssh credential without a pinned host key": {
			objs: func() []client.Object {
				return credentialObjects(paasv1beta1.GitCredentialSSHKey, "git.example.test", map[string][]byte{"ssh-privatekey": []byte("KEY")})
			},
			url:    "ssh://git@git.example.test/acme/web.git",
			reason: "GitCredentialInvalid",
		},
		"ssh credential for an https url": {
			objs: func() []client.Object {
				return credentialObjects(paasv1beta1.GitCredentialSSHKey, "git.example.test", sshValues())
			},
			url:    "https://git.example.test/acme/web.git",
			reason: "SourceUnsupported",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			c := reconcilerClient(t, append(tc.objs(), buildWithCredential(tc.url))...)

			// Act
			require.NoError(t, reconcileBuild(t, c, testBuildName))

			// Assert: failed with the reason, and no Pod or Secret copy was left behind
			require.Equal(t, tc.reason, failureReason(t, c))
			_, podExists := getPod(t, c)
			require.False(t, podExists)
			var secret corev1.Secret
			err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-git"}, &secret)
			require.True(t, apierrors.IsNotFound(err))
		})
	}
}

func TestBuildReconciler_aBuildWithoutACredentialRefCreatesNoSecret(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var secrets corev1.SecretList
	require.NoError(t, c.List(context.Background(), &secrets, client.InNamespace(testNS)))
	require.Empty(t, secrets.Items)
}

func TestBuildReconciler_refusesASecretCopyThatIsNotOwnedByTheBuild(t *testing.T) {
	// Arrange: something else already holds the name the copy would take
	squatter := &corev1.Secret{Name: testBuildName + "-git", Namespace: testNS, Data: map[string][]byte{"token": []byte("other")}}
	objs := append(credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues()),
		buildWithCredential("https://git.example.test/acme/web.git"), squatter)
	c := reconcilerClient(t, objs...)

	// Act
	err := reconcileBuild(t, c, testBuildName)

	// Assert
	require.Error(t, err)
	_, podExists := getPod(t, c)
	require.False(t, podExists)
}

// --- the commit that was built ---

func cloneTerminated(message string, exitCode int32) corev1.PodStatus {
	return corev1.PodStatus{
		Phase: corev1.PodRunning,
		InitContainerStatuses: []corev1.ContainerStatus{{
			Name:  "clone",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: exitCode, Message: message}},
		}},
	}
}

func TestBuildReconciler_recordsTheCommitTheCloneResolved(t *testing.T) {
	// Arrange
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, cloneTerminated(commitSHA, 0))

	// Act
	require.NoError(t, reconcileBuild(t, c, testBuildName))

	// Assert
	require.Equal(t, commitSHA, getBuild(t, c).Status.ResolvedCommit)
}

func TestBuildReconciler_ignoresACloneMessageThatIsNotACommit(t *testing.T) {
	cases := map[string]corev1.PodStatus{
		"garbage":           cloneTerminated("fatal: could not read Username", 0),
		"short sha":         cloneTerminated("0f8ec44", 0),
		"uppercase":         cloneTerminated("0F8EC446955BF272849A40F17F55DC363878C185", 0),
		"failed clone":      cloneTerminated(commitSHA, 1),
		"clone not started": {Phase: corev1.PodRunning},
	}
	for name, status := range cases {
		t.Run(name, func(t *testing.T) {
			c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
			require.NoError(t, reconcileBuild(t, c, testBuildName))
			setPodStatus(t, c, status)

			require.NoError(t, reconcileBuild(t, c, testBuildName))

			require.Empty(t, getBuild(t, c).Status.ResolvedCommit)
		})
	}
}

func TestBuildReconciler_keepsTheResolvedCommitWhenTheBuildEnds(t *testing.T) {
	c := reconcilerClient(t, gitBuild(paasv1beta1.BuilderBuildKit))
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	status := cloneTerminated(commitSHA, 0)
	status.Phase = corev1.PodFailed
	setPodStatus(t, c, status)

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	got := getBuild(t, c)
	require.Equal(t, paasv1beta1.BuildPhaseFailed, got.Status.Phase)
	require.Equal(t, commitSHA, got.Status.ResolvedCommit, "a failed build still says which commit it tried")
}

func TestBuildReconciler_refreshesAStaleSecretCopy(t *testing.T) {
	objs := append(credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues()),
		buildWithCredential("https://git.example.test/acme/web.git"))
	c := reconcilerClient(t, objs...)
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	var cred corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testCredentialSecret}, &cred))
	cred.Data["token"] = []byte("rotated")
	require.NoError(t, c.Update(context.Background(), &cred))
	require.NoError(t, c.Delete(context.Background(), &corev1.Pod{Name: testBuildName, Namespace: testNS}))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var copySecret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-git"}, &copySecret))
	require.Equal(t, "rotated", string(copySecret.Data["token"]))
}

func TestBuildReconciler_deletesTheSecretCopyOnceTheCloneHasFinished(t *testing.T) {
	objs := append(credentialObjects(paasv1beta1.GitCredentialHTTPSToken, "git.example.test", httpsValues()),
		buildWithCredential("https://git.example.test/acme/web.git"))
	c := reconcilerClient(t, objs...)
	require.NoError(t, reconcileBuild(t, c, testBuildName))
	setPodStatus(t, c, cloneTerminated(commitSHA, 0))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	var s corev1.Secret
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-git"}, &s)
	require.True(t, apierrors.IsNotFound(err), "the copy must not outlive the clone: %v", err)
}
