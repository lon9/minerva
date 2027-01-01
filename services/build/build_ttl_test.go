package build_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

const testTTL = 7 * 24 * time.Hour

func finishedBuild(phase paasv1beta1.BuildPhase, age time.Duration) *paasv1beta1.Build {
	b := gitBuild("")
	completed := metav1.NewTime(time.Now().Add(-age))
	b.Status.Phase = phase
	b.Status.CompletionTime = &completed
	return b
}

func releaseRefs(buildName string) *paasv1beta1.Release {
	return &paasv1beta1.Release{
		Name: "release-1", Namespace: testNS,
		Spec: paasv1beta1.ReleaseSpec{ApplicationRef: "app-1", BuildRef: buildName},
	}
}

func jobRefs(buildName string) *paasv1beta1.Job {
	return &paasv1beta1.Job{
		Name: "job-1", Namespace: testNS,
		Spec: paasv1beta1.JobSpec{Name: "migrate", DisplayName: "migrate", BuildRef: buildName},
	}
}

func functionVersionRefs(buildName string) *paasv1beta1.FunctionVersion {
	return &paasv1beta1.FunctionVersion{
		Name: "fnv-1", Namespace: testNS,
		Spec: paasv1beta1.FunctionVersionSpec{FunctionRef: "fn-1", BuildRef: buildName},
	}
}

func reconcileWithTTL(t *testing.T, c client.Client, reader client.Reader) (reconcile.Result, error) {
	t.Helper()
	cfg := reconcilerConfig()
	cfg.UnreferencedTTL = testTTL
	r := &build.BuildReconciler{Client: c, APIReader: reader, Scheme: c.Scheme(), Config: cfg}
	return r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})
}

func buildExists(t *testing.T, c client.Client) bool {
	t.Helper()
	var b paasv1beta1.Build
	err := c.Get(context.Background(), types.NamespacedName{Namespace: testNS, Name: testBuildName}, &b)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestBuildTTL_deletesUnreferencedBuildPastTTL(t *testing.T) {
	for _, phase := range []paasv1beta1.BuildPhase{paasv1beta1.BuildPhaseSucceeded, paasv1beta1.BuildPhaseFailed} {
		t.Run(string(phase), func(t *testing.T) {
			c := reconcilerClient(t, finishedBuild(phase, testTTL+time.Hour))

			_, err := reconcileWithTTL(t, c, c)

			require.NoError(t, err)
			require.False(t, buildExists(t, c))
		})
	}
}

func TestBuildTTL_keepsBuildUntilTTLAndRequeuesForTheRemainder(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL-time.Hour))

	res, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.True(t, buildExists(t, c))
	require.InDelta(t, float64(time.Hour), float64(res.RequeueAfter), float64(time.Minute))
}

func TestBuildTTL_keepsBuildReferencedByARelease(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), releaseRefs(testBuildName))

	res, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.True(t, buildExists(t, c))
	require.Positive(t, res.RequeueAfter, "a referenced Build is rechecked later, not forgotten")
}

func TestBuildTTL_ignoresReleasesThatReferenceOtherBuilds(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), releaseRefs("build-other"))

	_, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.False(t, buildExists(t, c))
}

// The Release appears only in the uncached reader, as when the cache lags the API server.
func TestBuildTTL_rechecksReferencesThroughTheAPIReaderNotTheCache(t *testing.T) {
	cached := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour))
	live := reconcilerClient(t, releaseRefs(testBuildName))

	_, err := reconcileWithTTL(t, cached, live)

	require.NoError(t, err)
	require.True(t, buildExists(t, cached))
}

// A Job runs its Build's image on every run, so the Build must outlive it (ADR-0085).
func TestBuildTTL_keepsBuildReferencedByAJob(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), jobRefs(testBuildName))

	res, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.True(t, buildExists(t, c))
	require.Positive(t, res.RequeueAfter, "a referenced Build is rechecked later, not forgotten")
}

func TestBuildTTL_ignoresJobsThatReferenceOtherBuilds(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), jobRefs("build-other"))

	_, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.False(t, buildExists(t, c))
}

func TestBuildTTL_rechecksJobReferencesThroughTheAPIReaderNotTheCache(t *testing.T) {
	cached := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour))
	live := reconcilerClient(t, jobRefs(testBuildName))

	_, err := reconcileWithTTL(t, cached, live)

	require.NoError(t, err)
	require.True(t, buildExists(t, cached))
}

func TestBuildTTL_disabledWhenTTLIsZero(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, 365*24*time.Hour))

	require.NoError(t, reconcileBuild(t, c, testBuildName))

	require.True(t, buildExists(t, c))
}

func TestBuildTTL_neverDeletesABuildThatIsStillRunning(t *testing.T) {
	b := finishedBuild(paasv1beta1.BuildPhaseRunning, testTTL+time.Hour)
	c := reconcilerClient(t, b)

	_, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.True(t, buildExists(t, c))
}

// A FunctionVersion serves its Build's image until it is pruned, so the Build
// must outlive it (ADR-0083).
func TestBuildTTL_keepsBuildReferencedByAFunctionVersion(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), functionVersionRefs(testBuildName))

	res, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.True(t, buildExists(t, c))
	require.Positive(t, res.RequeueAfter, "a referenced Build is rechecked later, not forgotten")
}

func TestBuildTTL_ignoresFunctionVersionsThatReferenceOtherBuilds(t *testing.T) {
	c := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), functionVersionRefs("build-other"))

	_, err := reconcileWithTTL(t, c, c)

	require.NoError(t, err)
	require.False(t, buildExists(t, c))
}

func TestBuildTTL_rechecksFunctionVersionReferencesThroughTheAPIReaderNotTheCache(t *testing.T) {
	cached := reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour))
	live := reconcilerClient(t, functionVersionRefs(testBuildName))

	_, err := reconcileWithTTL(t, cached, live)

	require.NoError(t, err)
	require.True(t, buildExists(t, cached))
}

// SCALE-007: rechecking many referenced Builds must not list the Namespace once
// per Build and kind.
func TestBuildTTL_listsTheReferrersOnceForTheReferencedBuildsOfANamespace(t *testing.T) {
	// Arrange: two expired Builds, each kept by a FunctionVersion.
	second := finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour)
	second.Name = "build-second"
	other := functionVersionRefs(second.Name)
	other.Name = "fnv-2"
	lists := 0
	c := interceptor.NewClient(reconcilerClient(t, finishedBuild(paasv1beta1.BuildPhaseSucceeded, testTTL+time.Hour), second,
		functionVersionRefs(testBuildName), other).(client.WithWatch), interceptor.Funcs{
		List: func(ctx context.Context, w client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			switch list.(type) {
			case *paasv1beta1.ReleaseList, *paasv1beta1.JobList, *paasv1beta1.FunctionVersionList:
				lists++
			}
			return w.List(ctx, list, opts...)
		},
	})
	cfg := reconcilerConfig()
	cfg.UnreferencedTTL = testTTL
	r := &build.BuildReconciler{Client: c, APIReader: c, Scheme: c.Scheme(), Config: cfg}

	// Act
	for _, name := range []string{testBuildName, second.Name} {
		_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: name})
		require.NoError(t, err)
	}

	// Assert
	require.Equal(t, 3, lists, "one list of each referring kind for the Namespace")
	require.True(t, buildExists(t, c))
}
