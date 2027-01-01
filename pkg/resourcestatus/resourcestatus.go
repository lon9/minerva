// Package resourcestatus builds the common ResourceStatus every service
// returns (ADR-0136) from the phase and conditions a controller recorded.
package resourcestatus

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// New builds a ResourceStatus.
func New(phase commonv1.ResourcePhase, reason, message string) *commonv1.ResourceStatus {
	return &commonv1.ResourceStatus{Phase: phase, Reason: reason, Message: message}
}

// Condition returns the condition of the given type, or nil.
func Condition(conditions []metav1.Condition, conditionType string) *metav1.Condition {
	for i := range conditions {
		if conditions[i].Type == conditionType {
			return &conditions[i]
		}
	}
	return nil
}

// ReasonOrDefault returns reason, or fallback when the controller recorded none.
func ReasonOrDefault(reason, fallback string) string {
	if reason == "" {
		return fallback
	}
	return reason
}

const (
	conditionReady    = "Ready"
	conditionDegraded = "Degraded"

	// ReasonNoActiveRelease is the Ready=False reason of an Application nobody
	// has deployed yet: nothing is moving, so it is settled (STOPPED) rather than
	// "in progress" forever.
	ReasonNoActiveRelease = "NoActiveRelease"
	// ReasonNoActiveVersion is the same for a Function without an active version.
	ReasonNoActiveVersion = "NoActiveVersion"
	ReasonSuspended       = "Suspended"
	ReasonPending         = "Pending"
	ReasonReady           = "Ready"
)

// FromConditions derives the common status of a resource that only carries
// Ready/Degraded conditions (Application, Function, Job, Bucket). Order: a
// suspended resource is STOPPED, Degraded=True is FAILED, a missing Ready
// condition is IN_PROGRESS/Pending (the controller has not reported yet),
// Ready=True is AVAILABLE, and Ready=False is IN_PROGRESS with the
// controller's reason - except NoActiveRelease/NoActiveVersion, which is
// STOPPED because nothing is rolling out (ADR-0136).
func FromConditions(conds []metav1.Condition, suspended bool) *commonv1.ResourceStatus {
	if suspended {
		return New(commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, ReasonSuspended, "")
	}
	if d := Condition(conds, conditionDegraded); d != nil && d.Status == metav1.ConditionTrue {
		return New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, ReasonOrDefault(d.Reason, conditionDegraded), d.Message)
	}
	ready := Condition(conds, conditionReady)
	switch {
	case ready == nil:
		return New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, ReasonPending, "")
	case ready.Status == metav1.ConditionTrue:
		return New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, ReasonReady, "")
	case ready.Reason == ReasonNoActiveRelease || ready.Reason == ReasonNoActiveVersion:
		return New(commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, ready.Reason, ready.Message)
	default:
		return New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, ReasonOrDefault(ready.Reason, "NotReady"), ready.Message)
	}
}
