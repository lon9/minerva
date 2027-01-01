package orchestrator

import (
	"context"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// Reasons for rollouts stalled by tenant-visible isolation limits (ADR-0081).
const (
	// reasonNonRootRequired: the image runs as root, which the Pod's fixed
	// runAsNonRoot refuses. The UID is never overridden.
	reasonNonRootRequired = "NonRootRequired"
	// reasonQuotaExceeded: the Environment's ResourceQuota rejected a Pod, e.g.
	// the extra Pods a canary needs next to the primary.
	reasonQuotaExceeded = "QuotaExceeded"
	// reasonImagePullFailed: the image cannot be pulled (deleted from the
	// registry, bad digest or name). Without it the rollout only surfaces as a
	// generic RollingOut until the progress deadline.
	reasonImagePullFailed = "ImagePullFailed"
	// reasonReadinessProbeFailed: the container runs but its readiness probe
	// never passes, typically because the app listens on a different port than
	// the Release's container port. Without it the rollout only surfaces as a
	// generic ProgressDeadlineExceeded after the deadline.
	reasonReadinessProbeFailed = "ReadinessProbeFailed"
	// reasonOutOfMemory: the container was killed for exceeding its memory
	// limit. It shows up as a crash loop, so it is checked first.
	reasonOutOfMemory = "OutOfMemory"
	// reasonCrashLoop: the container keeps exiting and kubelet backs off
	// restarting it. The cause is in the workload logs.
	reasonCrashLoop = "CrashLoop"
	// reasonUnschedulable: no node can fit the Pod's resource requests. The
	// scheduler's own message lists node names and counts, which tenants must not
	// see, so a fixed message is used instead.
	reasonUnschedulable = "Unschedulable"

	// readinessGrace is how long a running container may stay not Ready before
	// it is reported, so a slow but healthy start is not flagged.
	readinessGrace = time.Minute
	// readinessRecheck is how often a rolling-out Application is re-evaluated:
	// a probe that keeps failing changes no object, so nothing else wakes it.
	readinessRecheck = 15 * time.Second

	waitingCreateContainerConfigError = "CreateContainerConfigError"
	// kubelet's message for runAsNonRoot on an image that resolves to UID 0.
	messageRunsAsRoot    = "image will run as root"
	messageExceededQuota = "exceeded quota"
	hintNonRoot          = "the image runs as root; set a non-root USER in its Dockerfile: "

	waitingCrashLoopBackOff = "CrashLoopBackOff"
	terminatedOOMKilled     = "OOMKilled"

	messageOutOfMemory   = "the container was killed for exceeding its memory limit; raise the memory limit or reduce the app's memory use"
	messageUnschedulable = "no node has enough free capacity for the Pod's resource requests; lower the resource requests or contact the platform operator"
)

// isImagePullFailure reports whether a container is waiting because its image
// cannot be pulled.
func isImagePullFailure(w *corev1.ContainerStateWaiting) bool {
	if w == nil {
		return false
	}
	switch w.Reason {
	case "ImagePullBackOff", "ErrImagePull", "InvalidImageName":
		return true
	}
	return false
}

// wasOOMKilled reports whether the container's current or previous run was
// killed by the kernel for exceeding its memory limit.
func wasOOMKilled(cs corev1.ContainerStatus) bool {
	for _, t := range []*corev1.ContainerStateTerminated{cs.State.Terminated, cs.LastTerminationState.Terminated} {
		if t != nil && t.Reason == terminatedOOMKilled {
			return true
		}
	}
	return false
}

func crashLoopMessage(cs corev1.ContainerStatus) string {
	t := cs.LastTerminationState.Terminated
	if cs.State.Terminated != nil {
		t = cs.State.Terminated
	}
	if t != nil {
		return fmt.Sprintf("the container keeps exiting (exit code %d); check the workload logs for the cause", t.ExitCode)
	}
	return "the container keeps exiting; check the workload logs for the cause"
}

// isCrashLooping reports a container the kubelet keeps restarting. Besides
// Waiting/CrashLoopBackOff, the kubelet can leave the container in Terminated
// with a non-zero exit between restarts, so a restarted container that is
// currently down counts too.
func isCrashLooping(cs corev1.ContainerStatus) bool {
	if w := cs.State.Waiting; w != nil && w.Reason == waitingCrashLoopBackOff {
		return true
	}
	t := cs.State.Terminated
	return t != nil && t.ExitCode != 0 && cs.RestartCount > 0
}

// isUnschedulable reports whether the scheduler found no node for the Pod.
func isUnschedulable(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodScheduled && c.Status == corev1.ConditionFalse && c.Reason == corev1.PodReasonUnschedulable {
			return true
		}
	}
	return false
}

// diagnoseWorkload explains why a rollout is stuck, from the Deployment's
// ReplicaFailure condition and the current Release's Pods. ok is false when
// nothing points at an isolation limit.
func diagnoseWorkload(d *appsv1.Deployment, pods []corev1.Pod, releaseName string) (reason, message string, ok bool) {
	for _, pod := range pods {
		if pod.Labels[paasv1beta1.LabelReleaseID] != releaseName {
			continue
		}
		if reason, message, ok := diagnosePod(&pod); ok {
			return reason, message, true
		}
	}
	for _, c := range d.Status.Conditions {
		if c.Type == appsv1.DeploymentReplicaFailure && c.Status == corev1.ConditionTrue && strings.Contains(c.Message, messageExceededQuota) {
			return reasonQuotaExceeded, c.Message, true
		}
	}
	return "", "", false
}

// diagnosePod names the tenant-visible reason a single Pod cannot start, shared
// by Applications (Deployment Pods) and Functions (Knative Revision Pods).
func diagnosePod(pod *corev1.Pod) (reason, message string, ok bool) {
	for _, cs := range pod.Status.ContainerStatuses {
		w := cs.State.Waiting
		if w != nil && w.Reason == waitingCreateContainerConfigError && strings.Contains(w.Message, messageRunsAsRoot) {
			return reasonNonRootRequired, hintNonRoot + w.Message, true
		}
		if isImagePullFailure(w) {
			return reasonImagePullFailed, w.Message, true
		}
		if wasOOMKilled(cs) {
			return reasonOutOfMemory, messageOutOfMemory, true
		}
		if isCrashLooping(cs) {
			return reasonCrashLoop, crashLoopMessage(cs), true
		}
	}
	if isUnschedulable(pod) {
		return reasonUnschedulable, messageUnschedulable, true
	}
	return "", "", false
}

// probeDescription names the readiness probe of the Release's container for a
// message, e.g. "tcp port 80".
func probeDescription(p *corev1.Probe) string {
	switch {
	case p.TCPSocket != nil:
		return "tcp port " + p.TCPSocket.Port.String()
	case p.HTTPGet != nil:
		return fmt.Sprintf("http GET %s on port %s", p.HTTPGet.Path, p.HTTPGet.Port.String())
	case p.Exec != nil:
		return "exec command"
	}
	return "probe"
}

// diagnoseReadiness reports a container of the current Release that has been
// running for longer than readinessGrace without becoming Ready.
func diagnoseReadiness(d *appsv1.Deployment, pods []corev1.Pod, releaseName string, now time.Time) (reason, message string, ok bool) {
	var probe *corev1.Probe
	for _, c := range d.Spec.Template.Spec.Containers {
		if c.Name == containerName {
			probe = c.ReadinessProbe
		}
	}
	if probe == nil {
		return "", "", false
	}
	for _, pod := range pods {
		if pod.Labels[paasv1beta1.LabelReleaseID] != releaseName {
			continue
		}
		for _, cs := range pod.Status.ContainerStatuses {
			run := cs.State.Running
			if cs.Ready || run == nil || now.Sub(run.StartedAt.Time) < readinessGrace {
				continue
			}
			return reasonReadinessProbeFailed, fmt.Sprintf(
				"the container is running but its readiness probe (%s) has not passed for over %s; check that the app listens on that port (the Release's container port)",
				probeDescription(probe), readinessGrace), true
		}
	}
	return "", "", false
}

// diagnose refines a stalled observation's reason. Phase is left alone: a
// RollingOut Release may still recover (quota freed), and a Failed one stays
// Failed once the Deployment has given up.
func (r *ApplicationReconciler) diagnose(ctx context.Context, app *paasv1beta1.Application, rel *paasv1beta1.Release, obs rolloutObservation) (rolloutObservation, error) {
	stalled := obs.Phase == paasv1beta1.ReleasePhaseRollingOut ||
		(obs.Phase == paasv1beta1.ReleasePhaseFailed && obs.Reason == reasonProgressDeadline)
	if !stalled {
		return obs, nil
	}
	var d appsv1.Deployment
	if err := r.Get(ctx, client.ObjectKeyFromObject(app), &d); err != nil {
		return obs, client.IgnoreNotFound(err)
	}
	var pods corev1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(app.Namespace), client.MatchingLabels(selectorLabels(app))); err != nil {
		return rolloutObservation{}, err
	}
	if reason, message, ok := diagnoseWorkload(&d, pods.Items, rel.Name); ok {
		obs.Reason, obs.Message = reason, message
	} else if reason, message, ok := diagnoseReadiness(&d, pods.Items, rel.Name, r.now()); ok {
		obs.Reason, obs.Message = reason, message
	}
	return obs, nil
}

// podToApplicationRequest wakes the Application of a Pod stuck on a container
// config error, an image pull failure, a crash loop, an OOM kill or a failed
// scheduling. Such a Pod changes no Deployment status, so without this the
// reason (NonRootRequired) would only surface at the progress deadline.
func podToApplicationRequest(_ context.Context, obj client.Object) []ctrl.Request {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return nil
	}
	app := pod.Labels[paasv1beta1.LabelApplicationID]
	if app == "" {
		return nil
	}
	if podNeedsDiagnosis(pod) {
		return []ctrl.Request{{Namespace: pod.Namespace, Name: app}}
	}
	return nil
}

func podNeedsDiagnosis(pod *corev1.Pod) bool {
	if isUnschedulable(pod) {
		return true
	}
	for _, cs := range pod.Status.ContainerStatuses {
		w := cs.State.Waiting
		if w != nil && (w.Reason == waitingCreateContainerConfigError || isImagePullFailure(w)) {
			return true
		}
		if isCrashLooping(cs) {
			return true
		}
		if wasOOMKilled(cs) {
			return true
		}
	}
	return false
}
