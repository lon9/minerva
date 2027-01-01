package build_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

const otherNS = "env-other"

// queuedBuild is an unstarted git Build created `age` ago in ns.
func queuedBuild(ns, name string, age time.Duration) *paasv1beta1.Build {
	b := gitBuild(paasv1beta1.BuilderBuildKit)
	b.Namespace, b.Name = ns, name
	b.Labels[paasv1beta1.LabelBuildActive] = "true" // as BuildService creates it
	b.CreationTimestamp = metav1.NewTime(time.Now().Add(-age))
	return b
}

// activePod is the Pod of a Build that is already running in ns.
func activePod(ns, name string, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		Namespace: ns, Name: name, Labels: map[string]string{build.LabelBuildID: name},
		Status: corev1.PodStatus{Phase: phase},
	}
}

func activePods(ns string, n int) []client.Object {
	var out []client.Object
	for i := range n {
		out = append(out, activePod(ns, fmt.Sprintf("running-%s-%d", ns, i), corev1.PodRunning))
	}
	return out
}

func reconcileWith(t *testing.T, c client.Client, cfg build.ReconcilerConfig, ns, name string) reconcile.Result {
	t.Helper()
	r := &build.BuildReconciler{Client: c, Scheme: c.Scheme(), Config: cfg}
	res, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: ns, Name: name})
	require.NoError(t, err)
	return res
}

func podExists(t *testing.T, c client.Client, ns, name string) bool {
	t.Helper()
	var pod corev1.Pod
	err := c.Get(context.Background(), types.NamespacedName{Namespace: ns, Name: name}, &pod)
	if apierrors.IsNotFound(err) {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestBuildReconciler_QueuesBuildWhenEnvironmentIsAtItsConcurrencyLimit(t *testing.T) {
	// Arrange
	objs := append(activePods(testNS, 2), queuedBuild(testNS, testBuildName, time.Minute))
	c := reconcilerClient(t, objs...)

	// Act
	res := reconcileWith(t, c, reconcilerConfig(), testNS, testBuildName)

	// Assert
	require.False(t, podExists(t, c, testNS, testBuildName))
	require.Equal(t, paasv1beta1.BuildPhasePending, getBuild(t, c).Status.Phase)
	require.Positive(t, res.RequeueAfter)
}

func TestBuildReconciler_StartsBuildWhenEnvironmentIsBelowItsConcurrencyLimit(t *testing.T) {
	objs := append(activePods(testNS, 1), queuedBuild(testNS, testBuildName, time.Minute))
	c := reconcilerClient(t, objs...)

	reconcileWith(t, c, reconcilerConfig(), testNS, testBuildName)

	require.True(t, podExists(t, c, testNS, testBuildName))
}

func TestBuildReconciler_FinishedPodsDoNotOccupyConcurrencySlots(t *testing.T) {
	objs := []client.Object{
		activePod(testNS, "done-1", corev1.PodSucceeded), activePod(testNS, "done-2", corev1.PodFailed),
		queuedBuild(testNS, testBuildName, time.Minute),
	}
	c := reconcilerClient(t, objs...)

	reconcileWith(t, c, reconcilerConfig(), testNS, testBuildName)

	require.True(t, podExists(t, c, testNS, testBuildName))
}

func TestBuildReconciler_StartsWaitingBuildsOldestFirst(t *testing.T) {
	// Arrange: one slot is free and two Builds wait.
	objs := append(activePods(testNS, 1), queuedBuild(testNS, "build-old", 10*time.Minute), queuedBuild(testNS, "build-new", time.Minute))
	c := reconcilerClient(t, objs...)

	// Act: the newer Build is reconciled first.
	reconcileWith(t, c, reconcilerConfig(), testNS, "build-new")
	reconcileWith(t, c, reconcilerConfig(), testNS, "build-old")

	// Assert
	require.False(t, podExists(t, c, testNS, "build-new"))
	require.True(t, podExists(t, c, testNS, "build-old"))
}

func TestBuildReconciler_QueuesBuildWhenClusterWideLimitIsReached(t *testing.T) {
	cfg := reconcilerConfig()
	cfg.ConcurrencyGlobal = 3
	objs := append(activePods(otherNS, 2), activePods("env-third", 1)...)
	objs = append(objs, queuedBuild(testNS, testBuildName, time.Minute))
	c := reconcilerClient(t, objs...)

	res := reconcileWith(t, c, cfg, testNS, testBuildName)

	require.False(t, podExists(t, c, testNS, testBuildName))
	require.Positive(t, res.RequeueAfter)
}

func TestBuildReconciler_SaturatedEnvironmentDoesNotStarveOthersOfGlobalSlots(t *testing.T) {
	// Arrange: env-other is full (2 running) and has an older waiting Build; one
	// global slot is free and testNS's Build can use it.
	cfg := reconcilerConfig()
	cfg.ConcurrencyGlobal = 3
	objs := append(activePods(otherNS, 2), queuedBuild(otherNS, "build-blocked", time.Hour), queuedBuild(testNS, testBuildName, time.Minute))
	c := reconcilerClient(t, objs...)

	reconcileWith(t, c, cfg, testNS, testBuildName)

	require.True(t, podExists(t, c, testNS, testBuildName))
}

func TestBuildReconciler_HonoursConfiguredPerEnvironmentLimit(t *testing.T) {
	cfg := reconcilerConfig()
	cfg.ConcurrencyPerEnv = 1
	objs := append(activePods(testNS, 1), queuedBuild(testNS, testBuildName, time.Minute))
	c := reconcilerClient(t, objs...)

	reconcileWith(t, c, cfg, testNS, testBuildName)

	require.False(t, podExists(t, c, testNS, testBuildName))
}

// buildListRecorder remembers the selector of every Build LIST it serves.
type buildListRecorder struct {
	client.Client
	selectors []string
}

func (r *buildListRecorder) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if _, ok := list.(*paasv1beta1.BuildList); ok {
		var o client.ListOptions
		o.ApplyOptions(opts)
		sel := ""
		if o.LabelSelector != nil {
			sel = o.LabelSelector.String()
		}
		r.selectors = append(r.selectors, sel)
	}
	return r.Client.List(ctx, list, opts...)
}

func TestBuildReconciler_AdmissionReadsOnlyUnfinishedBuilds(t *testing.T) {
	// Arrange: a finished Build (no active label) sits next to the waiting one.
	finished := queuedBuild(testNS, "build-done", time.Hour)
	delete(finished.Labels, paasv1beta1.LabelBuildActive)
	finished.Status.Phase = paasv1beta1.BuildPhaseSucceeded
	c := reconcilerClient(t, finished, queuedBuild(testNS, testBuildName, time.Minute))
	rec := &buildListRecorder{Client: c}
	r := &build.BuildReconciler{Client: c, APIReader: rec, Scheme: c.Scheme(), Config: reconcilerConfig()}

	// Act
	_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: testBuildName})

	// Assert: the cost of admission must not grow with the number of finished Builds.
	require.NoError(t, err)
	require.NotEmpty(t, rec.selectors)
	for _, sel := range rec.selectors {
		require.Equal(t, paasv1beta1.LabelBuildActive+"=true", sel)
	}
}

func TestBuildReconciler_LabelsAnUnlabelledWaitingBuildBeforeAdmittingIt(t *testing.T) {
	// Arrange: the environment is full, and the Build was created without the label.
	b := queuedBuild(testNS, testBuildName, time.Minute)
	delete(b.Labels, paasv1beta1.LabelBuildActive)
	c := reconcilerClient(t, append(activePods(testNS, 2), b)...)

	// Act
	res := reconcileWith(t, c, reconcilerConfig(), testNS, testBuildName)

	// Assert: it is labelled (so later admissions see it) and still queued, not waved through.
	require.Equal(t, "true", getBuild(t, c).Labels[paasv1beta1.LabelBuildActive])
	require.False(t, podExists(t, c, testNS, testBuildName))
	require.Positive(t, res.RequeueAfter)
}

func TestBuildReconciler_DropsTheActiveLabelOnceTheBuildIsFinished(t *testing.T) {
	b := queuedBuild(testNS, testBuildName, time.Minute)
	b.Status.Phase = paasv1beta1.BuildPhaseFailed
	c := reconcilerClient(t, b)

	reconcileWith(t, c, reconcilerConfig(), testNS, testBuildName)

	require.NotContains(t, getBuild(t, c).Labels, paasv1beta1.LabelBuildActive)
}

// slowPodList lets a reconcile finish reading the Pods and then stalls it, so a
// second reconcile started meanwhile reads the same (stale) occupancy.
type slowPodList struct {
	client.Client
	delay time.Duration
}

func (s *slowPodList) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	err := s.Client.List(ctx, list, opts...)
	if _, ok := list.(*corev1.PodList); ok {
		time.Sleep(s.delay)
	}
	return err
}

func TestBuildReconciler_ConcurrentReconcilesDoNotBothTakeTheLastSlot(t *testing.T) {
	// Arrange: one slot per environment, two waiting Builds, one shared reconciler.
	cfg := reconcilerConfig()
	cfg.ConcurrencyPerEnv = 1
	c := reconcilerClient(t, queuedBuild(testNS, "a", 2*time.Minute), queuedBuild(testNS, "b", time.Minute))
	r := &build.BuildReconciler{Client: &slowPodList{Client: c, delay: 100 * time.Millisecond}, Scheme: c.Scheme(), Config: cfg}

	// Act
	var wg sync.WaitGroup
	for _, name := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Reconcile(context.Background(), reconcile.Request{Namespace: testNS, Name: name})
			require.NoError(t, err)
		}()
	}
	wg.Wait()

	// Assert
	started := 0
	for _, name := range []string{"a", "b"} {
		if podExists(t, c, testNS, name) {
			started++
		}
	}
	require.Equal(t, 1, started)
}
