package build_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

func wakeKeys(reqs []reconcile.Request) []string {
	var out []string
	for _, r := range reqs {
		out = append(out, r.Namespace+"/"+r.Name)
	}
	return out
}

func TestWaitingBuildsOnPodRelease_wakesWaitingBuildsWhenABuildPodFinishes(t *testing.T) {
	// Arrange
	c := reconcilerClient(t,
		queuedBuild(testNS, "waiting-a", time.Minute),
		queuedBuild(otherNS, "waiting-b", time.Minute),
	)
	finished := activePod(testNS, "done", corev1.PodSucceeded)

	// Act
	reqs := build.WaitingBuildsOnPodRelease(context.Background(), c, finished)

	// Assert
	require.ElementsMatch(t, []string{testNS + "/waiting-a", otherNS + "/waiting-b"}, wakeKeys(reqs))
}

func TestWaitingBuildsOnPodRelease_ignoresPodsThatStillHoldASlot(t *testing.T) {
	c := reconcilerClient(t, queuedBuild(testNS, "waiting-a", time.Minute))

	for _, phase := range []corev1.PodPhase{corev1.PodPending, corev1.PodRunning} {
		reqs := build.WaitingBuildsOnPodRelease(context.Background(), c, activePod(testNS, "busy", phase))
		require.Empty(t, reqs, string(phase))
	}
}

func TestWaitingBuildsOnPodRelease_ignoresPodsThatAreNotBuildPods(t *testing.T) {
	c := reconcilerClient(t, queuedBuild(testNS, "waiting-a", time.Minute))
	other := &corev1.Pod{Namespace: testNS, Name: "app", Status: corev1.PodStatus{Phase: corev1.PodSucceeded}}

	require.Empty(t, build.WaitingBuildsOnPodRelease(context.Background(), c, other))
}

func TestWaitingBuildsOnPodRelease_skipsBuildsThatAreFinishedOrAlreadyHavePods(t *testing.T) {
	finishedBuild := queuedBuild(testNS, "finished", time.Minute)
	finishedBuild.Status.Phase = paasv1beta1.BuildPhaseSucceeded
	started := queuedBuild(testNS, "started", time.Minute)
	c := reconcilerClient(t, finishedBuild, started, queuedBuild(testNS, "waiting-a", time.Minute),
		activePod(testNS, "started", corev1.PodRunning))

	reqs := build.WaitingBuildsOnPodRelease(context.Background(), c, activePod(testNS, "done", corev1.PodFailed))

	require.Equal(t, []string{testNS + "/waiting-a"}, wakeKeys(reqs))
}
