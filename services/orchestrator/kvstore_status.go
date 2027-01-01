package orchestrator

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

const (
	reasonKVReady            = "Ready"
	reasonKVProvisioning     = "Provisioning"
	reasonKVUpdating         = "Updating"
	reasonKVStopping         = "Stopping"
	reasonKVStarting         = "Starting"
	reasonKVStopped          = "Stopped"
	reasonKVDeploymentFailed = "DeploymentFailed"
	reasonKVDeleting         = "Deleting"
)

// kvObservation is what the Deployment says about a KVStore.
type kvObservation struct {
	Phase           paasv1beta1.KVPhase
	Reason, Message string
}

// observeKV maps the Deployment's progress onto the KVStore's phase. The status already
// recorded (and the reason of its Ready condition) tells a first start from a restart and a
// start from a stop.
func observeKV(kv *paasv1beta1.KVStore, dep *appsv1.Deployment, beforeReason string) kvObservation {
	if dep == nil {
		return kvObservation{Phase: paasv1beta1.KVPhaseProvisioning, Reason: reasonKVProvisioning, Message: "creating the Valkey Deployment"}
	}
	if failed, msg := deploymentGaveUp(dep); failed {
		return kvObservation{Phase: paasv1beta1.KVPhaseFailed, Reason: reasonKVDeploymentFailed, Message: msg}
	}
	caughtUp := dep.Status.ObservedGeneration >= dep.Generation
	st := dep.Status
	if kv.Spec.Suspended {
		// Replicas leaves out Pods that are shutting down, so a Pod still in Terminating
		// (it holds the data until it exits) keeps the store in Stopping.
		terminating := st.TerminatingReplicas != nil && *st.TerminatingReplicas > 0
		if caughtUp && st.Replicas == 0 && !terminating {
			return kvObservation{Phase: paasv1beta1.KVPhaseStopped, Reason: reasonKVStopped, Message: "stopped; the store is empty when it starts again"}
		}
		return kvObservation{Phase: paasv1beta1.KVPhaseUpdating, Reason: reasonKVStopping, Message: "waiting for the Pod to go away"}
	}
	if caughtUp && st.Replicas == 1 && st.UpdatedReplicas == 1 && st.ReadyReplicas == 1 {
		return kvObservation{Phase: paasv1beta1.KVPhaseReady, Reason: reasonKVReady, Message: "ready"}
	}
	switch kv.Status.Phase {
	case "", paasv1beta1.KVPhaseProvisioning:
		return kvObservation{Phase: paasv1beta1.KVPhaseProvisioning, Reason: reasonKVProvisioning, Message: "waiting for the Pod to become ready"}
	case paasv1beta1.KVPhaseStopped:
		return kvObservation{Phase: paasv1beta1.KVPhaseUpdating, Reason: reasonKVStarting, Message: "waiting for the Pod to become ready"}
	}
	if beforeReason == reasonKVStarting {
		return kvObservation{Phase: paasv1beta1.KVPhaseUpdating, Reason: reasonKVStarting, Message: "waiting for the Pod to become ready"}
	}
	return kvObservation{Phase: paasv1beta1.KVPhaseUpdating, Reason: reasonKVUpdating, Message: "re-creating the Pod; the store is empty afterwards"}
}

// deploymentGaveUp is true once the Deployment controller stops trying (ProgressDeadlineExceeded).
func deploymentGaveUp(dep *appsv1.Deployment) (bool, string) {
	for _, c := range dep.Status.Conditions {
		if c.Type == appsv1.DeploymentProgressing && c.Status == corev1.ConditionFalse && c.Reason == "ProgressDeadlineExceeded" {
			return true, truncate(c.Message, maxNotificationMessageBytes)
		}
	}
	return false, ""
}
