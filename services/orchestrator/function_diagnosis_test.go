package orchestrator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

func functionPod(revision string, status corev1.ContainerStatus) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "pod-" + revision, Namespace: fnNamespace,
			Labels: map[string]string{knativeConfigurationLabel: fnName, knativeRevisionLabel: revision},
		},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{status}},
	}
}

func crashLooping() corev1.ContainerStatus {
	return corev1.ContainerStatus{
		Name:                 "user-container",
		State:                corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: waitingCrashLoopBackOff}},
		LastTerminationState: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}},
	}
}

func TestFunctionReconciler_aCrashLoopingPodOfThePreparingRevisionIsDiagnosed(t *testing.T) {
	// Arrange: Knative still says "preparing" while the Revision's Pod crash-loops.
	h := newFnHarness(t, append(fnObjects(fnVerA), functionPod(fnName+"-"+fnVerA, crashLooping()))...)
	h.reconcile()
	h.knativeReports("", "Unknown", "Deploying", "")

	// Act
	h.reconcile()

	// Assert
	ready := condition(h.function(), paasv1beta1.ConditionFunctionReady)
	require.Equal(t, reasonCrashLoop, ready.Reason)
	require.Contains(t, ready.Message, "exit code 1")
}

func TestFunctionReconciler_aCrashLoopingPodOfAnotherRevisionIsIgnored(t *testing.T) {
	h := newFnHarness(t, append(fnObjects(fnVerA), functionPod(fnName+"-"+fnVerB, crashLooping()))...)
	h.reconcile()
	h.knativeReports("", "Unknown", "Deploying", "")

	h.reconcile()

	require.Equal(t, reasonVersionNotReady, condition(h.function(), paasv1beta1.ConditionFunctionReady).Reason)
}

func TestPodToFunctionRequest_wakesTheFunctionOfAStuckKnativePod(t *testing.T) {
	reqs := podToFunctionRequest(context.Background(), functionPod("x", crashLooping()))
	require.Len(t, reqs, 1)
	require.Equal(t, fnName, reqs[0].Name)
	require.Empty(t, podToFunctionRequest(context.Background(), functionPod("x", corev1.ContainerStatus{})))
}

// Between two restarts the kubelet can leave the container in Terminated
// rather than Waiting/CrashLoopBackOff (seen on Kind); it is still a crash loop.
func TestDiagnosePod_aRepeatedlyTerminatingContainerIsACrashLoop(t *testing.T) {
	// Arrange
	terminated := &corev1.ContainerStateTerminated{ExitCode: 1, Reason: "Error"}
	pod := functionPod("x", corev1.ContainerStatus{
		Name: "app", RestartCount: 5,
		State:                corev1.ContainerState{Terminated: terminated},
		LastTerminationState: corev1.ContainerState{Terminated: terminated},
	})

	// Act
	reason, message, ok := diagnosePod(pod)

	// Assert
	require.True(t, ok)
	require.Equal(t, reasonCrashLoop, reason)
	require.Contains(t, message, "exit code 1")
	require.Len(t, podToFunctionRequest(context.Background(), pod), 1)
}

func TestDiagnosePod_aFirstTimeExitIsNotYetACrashLoop(t *testing.T) {
	pod := functionPod("x", corev1.ContainerStatus{
		Name:  "app",
		State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}},
	})

	_, _, ok := diagnosePod(pod)

	require.False(t, ok)
}
