package orchestrator

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	rootImageMessage = "container has runAsNonRoot and image will run as root (pod: \"web-abc\", container: app)"
	quotaMessage     = "pods \"web-abc\" is forbidden: exceeded quota: env-quota, requested: requests.cpu=500m, used: requests.cpu=1, limited: requests.cpu=1"
)

func podWaiting(release, reason, message string) corev1.Pod {
	return corev1.Pod{
		Name: "web-abc", Labels: map[string]string{paasv1beta1.LabelReleaseID: release, paasv1beta1.LabelApplicationID: testAppName, labelSelectorName: testAppName},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "app", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason, Message: message}},
		}}},
	}
}

func replicaFailure(message string) *appsv1.Deployment {
	return &appsv1.Deployment{Status: appsv1.DeploymentStatus{Conditions: []appsv1.DeploymentCondition{{
		Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue, Reason: "FailedCreate", Message: message,
	}}}}
}

func TestDiagnoseWorkload_mapsARootImageToNonRootRequired(t *testing.T) {
	// Arrange
	pods := []corev1.Pod{podWaiting(relA, "CreateContainerConfigError", rootImageMessage)}

	// Act
	reason, message, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	// Assert
	require.True(t, ok)
	require.Equal(t, reasonNonRootRequired, reason)
	require.Contains(t, message, "USER")
	require.Contains(t, message, rootImageMessage)
}

func TestDiagnoseWorkload_ignoresPodsOfAnotherRelease(t *testing.T) {
	pods := []corev1.Pod{podWaiting(relB, "CreateContainerConfigError", rootImageMessage)}

	_, _, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	require.False(t, ok)
}

func TestDiagnoseWorkload_otherContainerConfigErrorsAreNotNonRoot(t *testing.T) {
	pods := []corev1.Pod{podWaiting(relA, "CreateContainerConfigError", "secret \"x\" not found")}

	_, _, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	require.False(t, ok)
}

func TestDiagnoseWorkload_mapsAQuotaRejectionToQuotaExceeded(t *testing.T) {
	reason, message, ok := diagnoseWorkload(replicaFailure(quotaMessage), nil, relA)

	require.True(t, ok)
	require.Equal(t, reasonQuotaExceeded, reason)
	require.Contains(t, message, quotaMessage)
}

func TestDiagnoseWorkload_replicaFailureWithoutQuotaIsNotMapped(t *testing.T) {
	_, _, ok := diagnoseWorkload(replicaFailure("pods \"web\" is forbidden: violates PodSecurity"), nil, relA)

	require.False(t, ok)
}

func TestDiagnoseWorkload_healthyWorkloadHasNothingToReport(t *testing.T) {
	_, _, ok := diagnoseWorkload(&appsv1.Deployment{}, []corev1.Pod{{}}, relA)

	require.False(t, ok)
}

func TestApplicationReconciler_rootImageSurfacesNonRootRequiredWhileRollingOut(t *testing.T) {
	// Arrange: the first rollout is under way and its Pod cannot start as non-root
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	pod := podWaiting(relA, "CreateContainerConfigError", rootImageMessage)
	pod.Namespace = testNS
	require.NoError(t, h.c.Create(context.Background(), &pod))

	// Act
	h.reconcile()

	// Assert: still RollingOut (the Deployment has not given up) but the reason is visible
	rel := h.release(relA)
	reason, status := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonNonRootRequired, reason)
	require.Equal(t, metav1.ConditionFalse, status)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, rel.Status.Phase)
}

func TestApplicationReconciler_newPodFailuresSurfaceOnTheReleaseWhileRollingOut(t *testing.T) {
	tests := map[string]struct {
		pod    corev1.Pod
		reason string
	}{
		"oom":           {podTerminatedBefore(relA, "CrashLoopBackOff", "OOMKilled", 137), reasonOutOfMemory},
		"crash loop":    {podTerminatedBefore(relA, "CrashLoopBackOff", "Error", 1), reasonCrashLoop},
		"unschedulable": {podUnschedulable(relA), reasonUnschedulable},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
			h.reconcile()
			pod := tc.pod
			pod.Namespace = testNS
			require.NoError(t, h.c.Create(context.Background(), &pod))

			// Act
			h.reconcile()

			// Assert
			rel := h.release(relA)
			reason, status := readyReason(rel.Status.Conditions)
			require.Equal(t, tc.reason, reason)
			require.Equal(t, metav1.ConditionFalse, status)
			require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, rel.Status.Phase)
		})
	}
}

func TestApplicationReconciler_quotaRejectionSurfacesQuotaExceededAndKeepsTheFailedPhase(t *testing.T) {
	// Arrange: the Deployment controller could not create Pods and has now given up
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	var d appsv1.Deployment
	h.get(&d, testAppName)
	d.Status = appsv1.DeploymentStatus{ObservedGeneration: d.Generation, Conditions: []appsv1.DeploymentCondition{
		{Type: appsv1.DeploymentReplicaFailure, Status: corev1.ConditionTrue, Reason: "FailedCreate", Message: quotaMessage},
		{Type: appsv1.DeploymentProgressing, Status: corev1.ConditionFalse, Reason: "ProgressDeadlineExceeded", Message: "deadline"},
	}}
	require.NoError(t, h.c.Status().Update(context.Background(), &d))

	// Act
	h.reconcile()

	// Assert
	rel := h.release(relA)
	reason, _ := readyReason(rel.Status.Conditions)
	require.Equal(t, reasonQuotaExceeded, reason)
	require.Equal(t, paasv1beta1.ReleasePhaseFailed, rel.Status.Phase)
}

func TestPodToApplicationRequest_wakesTheApplicationOfAPodStuckOnContainerConfig(t *testing.T) {
	pod := podWaiting(relA, "CreateContainerConfigError", rootImageMessage)
	pod.Namespace = testNS

	reqs := podToApplicationRequest(context.Background(), &pod)

	require.Len(t, reqs, 1)
	require.Equal(t, testAppName, reqs[0].Name)
	require.Equal(t, testNS, reqs[0].Namespace)
}

func TestPodToApplicationRequest_ignoresHealthyAndUnlabelledPods(t *testing.T) {
	healthy := podWaiting(relA, "ContainerCreating", "")
	unlabelled := podWaiting(relA, "CreateContainerConfigError", rootImageMessage)
	unlabelled.Labels = nil

	require.Empty(t, podToApplicationRequest(context.Background(), &healthy))
	require.Empty(t, podToApplicationRequest(context.Background(), &unlabelled))
}

func TestDiagnoseWorkload_mapsAnUnpullableImageToImagePullFailed(t *testing.T) {
	for _, waiting := range []string{"ImagePullBackOff", "ErrImagePull", "InvalidImageName"} {
		t.Run(waiting, func(t *testing.T) {
			// Arrange
			pods := []corev1.Pod{podWaiting(relA, waiting, "Back-off pulling image \"registry/app@sha256:dead\"")}

			// Act
			reason, message, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

			// Assert
			require.True(t, ok)
			require.Equal(t, reasonImagePullFailed, reason)
			require.Contains(t, message, "sha256:dead")
		})
	}
}

func TestDiagnoseWorkload_imagePullFailureOfAnotherReleaseIsIgnored(t *testing.T) {
	pods := []corev1.Pod{podWaiting(relB, "ImagePullBackOff", "x")}

	_, _, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	require.False(t, ok)
}

func TestPodToApplicationRequest_wakesTheApplicationOfAnImagePullFailure(t *testing.T) {
	pod := podWaiting(relA, "ImagePullBackOff", "x")

	reqs := podToApplicationRequest(context.Background(), &pod)

	require.Len(t, reqs, 1)
	require.Equal(t, testAppName, reqs[0].Name)
}

// podTerminatedBefore is a container waiting (typically in CrashLoopBackOff)
// whose previous run ended with lastReason and exitCode.
func podTerminatedBefore(release, waitingReason, lastReason string, exitCode int32) corev1.Pod {
	pod := podWaiting(release, waitingReason, "back-off 5m0s restarting failed container")
	pod.Status.ContainerStatuses[0].LastTerminationState = corev1.ContainerState{
		Terminated: &corev1.ContainerStateTerminated{Reason: lastReason, ExitCode: exitCode},
	}
	return pod
}

func podUnschedulable(release string) corev1.Pod {
	return corev1.Pod{
		Name: "web-abc", Labels: map[string]string{paasv1beta1.LabelReleaseID: release, paasv1beta1.LabelApplicationID: testAppName, labelSelectorName: testAppName},
		Status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
			Message: "0/3 nodes are available: 3 Insufficient memory. node names: worker-a, worker-b, worker-c",
		}}},
	}
}

func TestDiagnoseWorkload_mapsAnOOMKilledContainerToOutOfMemory(t *testing.T) {
	for _, waiting := range []string{"CrashLoopBackOff", "RunContainerError", ""} {
		t.Run("waiting="+waiting, func(t *testing.T) {
			// Arrange: OOMKilled wins over the generic crash loop it causes.
			pods := []corev1.Pod{podTerminatedBefore(relA, waiting, "OOMKilled", 137)}

			// Act
			reason, message, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

			// Assert
			require.True(t, ok)
			require.Equal(t, reasonOutOfMemory, reason)
			require.Contains(t, message, "memory")
		})
	}
}

func TestDiagnoseWorkload_mapsACrashLoopToCrashLoopWithTheExitCode(t *testing.T) {
	// Arrange
	pods := []corev1.Pod{podTerminatedBefore(relA, "CrashLoopBackOff", "Error", 2)}

	// Act
	reason, message, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	// Assert
	require.True(t, ok)
	require.Equal(t, reasonCrashLoop, reason)
	require.Contains(t, message, "exit code 2")
	require.Contains(t, message, "logs")
}

func TestDiagnoseWorkload_aCrashLoopWithoutAPreviousRunStillReportsCrashLoop(t *testing.T) {
	pods := []corev1.Pod{podWaiting(relA, "CrashLoopBackOff", "back-off")}

	reason, _, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	require.True(t, ok)
	require.Equal(t, reasonCrashLoop, reason)
}

func TestDiagnoseWorkload_mapsAnUnschedulablePodWithoutLeakingClusterDetail(t *testing.T) {
	// Arrange
	pods := []corev1.Pod{podUnschedulable(relA)}

	// Act
	reason, message, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	// Assert
	require.True(t, ok)
	require.Equal(t, reasonUnschedulable, reason)
	require.Contains(t, message, "resource requests")
	require.NotContains(t, message, "worker-a", "node names are cluster internals, not tenant-visible")
	require.NotContains(t, message, "0/3")
}

func TestDiagnoseWorkload_newDiagnosesIgnorePodsOfAnotherRelease(t *testing.T) {
	for name, pod := range map[string]corev1.Pod{
		"oom":           podTerminatedBefore(relB, "CrashLoopBackOff", "OOMKilled", 137),
		"crash loop":    podTerminatedBefore(relB, "CrashLoopBackOff", "Error", 1),
		"unschedulable": podUnschedulable(relB),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, ok := diagnoseWorkload(&appsv1.Deployment{}, []corev1.Pod{pod}, relA)

			require.False(t, ok)
		})
	}
}

func TestDiagnoseWorkload_aSchedulablePendingPodIsNotUnschedulable(t *testing.T) {
	// Arrange: Pending only because the image is still being pulled.
	pod := podUnschedulable(relA)
	pod.Status.Conditions[0].Status = corev1.ConditionTrue

	// Act
	_, _, ok := diagnoseWorkload(&appsv1.Deployment{}, []corev1.Pod{pod}, relA)

	// Assert
	require.False(t, ok)
}

func TestDiagnoseWorkload_imagePullFailureStillWinsOverTheNewDiagnoses(t *testing.T) {
	// Arrange
	pods := []corev1.Pod{podTerminatedBefore(relA, "ImagePullBackOff", "OOMKilled", 137)}

	// Act
	reason, _, ok := diagnoseWorkload(&appsv1.Deployment{}, pods, relA)

	// Assert
	require.True(t, ok)
	require.Equal(t, reasonImagePullFailed, reason)
}

func TestPodToApplicationRequest_wakesTheApplicationOfACrashingOrUnschedulablePod(t *testing.T) {
	for name, pod := range map[string]corev1.Pod{
		"crash loop":    podWaiting(relA, "CrashLoopBackOff", "back-off"),
		"oom":           podTerminatedBefore(relA, "", "OOMKilled", 137),
		"unschedulable": podUnschedulable(relA),
	} {
		t.Run(name, func(t *testing.T) {
			reqs := podToApplicationRequest(context.Background(), &pod)

			require.Len(t, reqs, 1)
			require.Equal(t, testAppName, reqs[0].Name)
		})
	}
}

var readinessNow = time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)

func podRunning(release string, ready bool, startedAgo time.Duration) corev1.Pod {
	return corev1.Pod{
		Name: "web-abc", Labels: map[string]string{paasv1beta1.LabelReleaseID: release, paasv1beta1.LabelApplicationID: testAppName, labelSelectorName: testAppName},
		Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
			Name: "app", Ready: ready,
			State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(readinessNow.Add(-startedAgo))}},
		}}},
	}
}

func deploymentWithReadiness(probe *corev1.Probe) *appsv1.Deployment {
	return &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
		Containers: []corev1.Container{{Name: "app", ReadinessProbe: probe}},
	}}}}
}

func tcpProbe(port int) *corev1.Probe {
	return &corev1.Probe{TCPSocket: &corev1.TCPSocketAction{Port: intstr.FromInt32(int32(port))}}
}

func TestDiagnoseReadiness_reportsARunningPodThatStaysNotReady(t *testing.T) {
	// Arrange
	d := deploymentWithReadiness(tcpProbe(80))
	pods := []corev1.Pod{podRunning(relA, false, 2*readinessGrace)}

	// Act
	reason, message, ok := diagnoseReadiness(d, pods, relA, readinessNow)

	// Assert
	require.True(t, ok)
	require.Equal(t, reasonReadinessProbeFailed, reason)
	require.Contains(t, message, "tcp port 80")
	require.Contains(t, message, "listens on")
}

func TestDiagnoseReadiness_namesAnHTTPProbeByPathAndPort(t *testing.T) {
	d := deploymentWithReadiness(&corev1.Probe{
		HTTPGet: &corev1.HTTPGetAction{Path: "/healthz", Port: intstr.FromInt32(8080)}})

	_, message, ok := diagnoseReadiness(d, []corev1.Pod{podRunning(relA, false, 2*readinessGrace)}, relA, readinessNow)

	require.True(t, ok)
	require.Contains(t, message, "http GET /healthz on port 8080")
}

func TestDiagnoseReadiness_givesAFreshPodTimeToStart(t *testing.T) {
	d := deploymentWithReadiness(tcpProbe(80))

	_, _, ok := diagnoseReadiness(d, []corev1.Pod{podRunning(relA, false, readinessGrace/2)}, relA, readinessNow)

	require.False(t, ok)
}

func TestDiagnoseReadiness_readyPodHasNothingToReport(t *testing.T) {
	d := deploymentWithReadiness(tcpProbe(80))

	_, _, ok := diagnoseReadiness(d, []corev1.Pod{podRunning(relA, true, 2*readinessGrace)}, relA, readinessNow)

	require.False(t, ok)
}

func TestDiagnoseReadiness_ignoresPodsOfAnotherRelease(t *testing.T) {
	d := deploymentWithReadiness(tcpProbe(80))

	_, _, ok := diagnoseReadiness(d, []corev1.Pod{podRunning(relB, false, 2*readinessGrace)}, relA, readinessNow)

	require.False(t, ok)
}

func TestDiagnoseReadiness_withoutAProbeThereIsNothingToBlame(t *testing.T) {
	d := deploymentWithReadiness(nil)

	_, _, ok := diagnoseReadiness(d, []corev1.Pod{podRunning(relA, false, 2*readinessGrace)}, relA, readinessNow)

	require.False(t, ok)
}

func TestApplicationReconciler_reportsAReadinessProbeThatNeverPassesAndKeepsRechecking(t *testing.T) {
	// Arrange: A's Deployment exists but its Pod never becomes Ready
	h := newHarness(t, false, appWith(relA, nil), releaseNamed(relA, "", nil), imageBuild())
	h.reconcile()
	res := h.reconcile()
	require.Equal(t, readinessRecheck, res.RequeueAfter, "a rolling-out Application must be re-evaluated: a failing probe changes no object")
	pod := podRunning(relA, false, 0)
	pod.Namespace = testNS
	pod.Status.ContainerStatuses[0].State.Running.StartedAt = metav1.NewTime(h.now.Add(-2 * readinessGrace))
	require.NoError(t, h.c.Create(context.Background(), &pod))

	// Act
	h.reconcile()

	// Assert
	rel := h.release(relA)
	require.Equal(t, paasv1beta1.ReleasePhaseRollingOut, rel.Status.Phase)
	ready := apimeta.FindStatusCondition(rel.Status.Conditions, paasv1beta1.ConditionReleaseReady)
	require.NotNil(t, ready)
	require.Equal(t, reasonReadinessProbeFailed, ready.Reason)
	require.Contains(t, ready.Message, "readiness probe")
}
