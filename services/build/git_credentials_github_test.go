package build_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

type fakeGitHubMinter struct {
	token string
	err   error

	calls                             int
	gotProject, gotEnv, gotCredential string
}

func (f *fakeGitHubMinter) MintGitHubToken(_ context.Context, projectID, environmentID, gitCredentialID string) (string, error) {
	f.calls++
	f.gotProject, f.gotEnv, f.gotCredential = projectID, environmentID, gitCredentialID
	return f.token, f.err
}

func githubAppCredentialObject() *paasv1beta1.GitCredential {
	return &paasv1beta1.GitCredential{
		Name: testCredentialID, Namespace: testNS,
		Spec: paasv1beta1.GitCredentialSpec{
			DisplayName: "acme/web", Type: paasv1beta1.GitCredentialGitHubApp, Host: "github.com",
			GitHub: &paasv1beta1.GitCredentialGitHub{InstallationID: 7, RepositoryID: 99, RepositoryFullName: "acme/web"},
		},
	}
}

func reconcileWithMinter(t *testing.T, c client.Client, minter build.GitHubTokenMinter) error {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: reconcilerConfig(), GitHubTokens: minter}
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
	return err
}

func TestBuildReconciler_mintsAGitHubTokenForTheBuildsProjectAndStoresItAsAnHTTPSCredential(t *testing.T) {
	// Arrange
	c := reconcilerClient(t, githubAppCredentialObject(), buildWithCredential("https://github.com/acme/web.git"))
	minter := &fakeGitHubMinter{token: "ghs_installation"}

	// Act
	require.NoError(t, reconcileWithMinter(t, c, minter))

	// Assert: minted for exactly this Build's Project, Environment and credential
	require.Equal(t, [3]string{testProject, testEnvID, testCredentialID}, [3]string{minter.gotProject, minter.gotEnv, minter.gotCredential})
	var secret corev1.Secret
	require.NoError(t, c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName + "-git"}, &secret))
	require.Equal(t, map[string][]byte{"username": []byte("x-access-token"), "token": []byte("ghs_installation")}, secret.Data)
	require.Len(t, secret.OwnerReferences, 1, "the token Secret goes away with the Build")
	pod, ok := getPod(t, c)
	require.True(t, ok)
	for _, ctr := range append(append([]corev1.Container{}, pod.Spec.InitContainers...), pod.Spec.Containers...) {
		mounted := false
		for _, m := range ctr.VolumeMounts {
			mounted = mounted || m.Name == "git-credentials"
		}
		require.Equal(t, ctr.Name == "clone", mounted, "only the clone step may see the token: %s", ctr.Name)
	}
}

func TestBuildReconciler_aSecondReconcileDoesNotMintAgain(t *testing.T) {
	c := reconcilerClient(t, githubAppCredentialObject(), buildWithCredential("https://github.com/acme/web.git"))
	minter := &fakeGitHubMinter{token: "ghs_installation"}

	require.NoError(t, reconcileWithMinter(t, c, minter))
	require.NoError(t, reconcileWithMinter(t, c, minter))

	require.Equal(t, 1, minter.calls, "the Pod exists, so no new token is needed")
}

func TestBuildReconciler_failsTheBuildWhenTheTokenCanNeverBeMinted(t *testing.T) {
	cases := map[string]struct {
		minter build.GitHubTokenMinter
	}{
		"installation suspended or repository removed": {&fakeGitHubMinter{err: &build.GitHubTokenUnavailableError{Message: "installation is suspended"}}},
		"GitHub App not enabled":                       {nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := reconcilerClient(t, githubAppCredentialObject(), buildWithCredential("https://github.com/acme/web.git"))

			require.NoError(t, reconcileWithMinter(t, c, tc.minter))

			require.Equal(t, "GitHubInstallationUnavailable", failureReason(t, c))
			_, podExists := getPod(t, c)
			require.False(t, podExists)
		})
	}
}

func TestBuildReconciler_retriesWhenMintingFailsTransiently(t *testing.T) {
	c := reconcilerClient(t, githubAppCredentialObject(), buildWithCredential("https://github.com/acme/web.git"))

	err := reconcileWithMinter(t, c, &fakeGitHubMinter{err: errors.New("unavailable")})

	require.Error(t, err, "a transient failure must requeue, not fail the Build")
	require.NotEqual(t, paasv1beta1.BuildPhaseFailed, getBuild(t, c).Status.Phase)
	_, podExists := getPod(t, c)
	require.False(t, podExists)
}

func TestBuildReconciler_aGitHubAppCredentialIsOnlyForGitHub(t *testing.T) {
	c := reconcilerClient(t, githubAppCredentialObject(), buildWithCredential("https://evil.example.test/acme/web.git"))
	minter := &fakeGitHubMinter{token: "ghs_installation"}

	require.NoError(t, reconcileWithMinter(t, c, minter))

	require.Equal(t, "GitCredentialInvalid", failureReason(t, c))
	require.Zero(t, minter.calls, "no token may be minted for a URL on another host")
}
