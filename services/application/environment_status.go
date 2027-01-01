package application

import (
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/resourcestatus"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// Reasons EnvironmentStatus reports itself; the rest come from the
// Orchestrator's NamespaceReady condition.
const (
	// ReasonAwaitingProvisioning is an Environment whose CRD does not exist yet:
	// the CRD is created with the first workload (DES-17, IMP-44).
	ReasonAwaitingProvisioning = "AwaitingProvisioning"
	reasonEnvironmentPending   = "Pending"
	reasonEnvironmentDeleting  = "Deleting"
)

// environmentFailureReasons are the NamespaceReady=False reasons the
// Orchestrator records when it cannot make progress without someone acting.
var environmentFailureReasons = map[string]bool{
	"IsolationMissing":  true,
	"NamespaceConflict": true,
	"ApplyFailed":       true,
}

// EnvironmentStatus is the common view of an Environment (ADR-0136, ADR-0102
// 3.1). env is nil when the Environment exists but its CRD has not been
// created yet.
func EnvironmentStatus(env *paasv1beta1.Environment) *commonv1.ResourceStatus {
	if env == nil {
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, ReasonAwaitingProvisioning,
			"nothing has been created in this Environment yet: its Namespace is created with the first workload (an Application, Function or Database)")
	}
	if !env.DeletionTimestamp.IsZero() {
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, reasonEnvironmentDeleting, "")
	}
	cond := apimeta.FindStatusCondition(env.Status.Conditions, paasv1beta1.ConditionNamespaceReady)
	switch {
	case cond == nil:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, reasonEnvironmentPending, "waiting for the Orchestrator to create the Namespace")
	case cond.Status == metav1.ConditionTrue:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, resourcestatus.ReasonOrDefault(cond.Reason, "Ready"), "")
	case environmentFailureReasons[cond.Reason]:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, cond.Reason, cond.Message)
	default:
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, resourcestatus.ReasonOrDefault(cond.Reason, reasonEnvironmentPending), cond.Message)
	}
}
