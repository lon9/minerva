package function

import (
	"testing"

	"github.com/stretchr/testify/assert"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

// The controller writes no status while it cannot apply the workload (for example, while
// Knative's webhook is down), so the condition of before the activation stays behind.
func TestFunctionStatus_isInProgressWhenTheNoActiveVersionConditionIsStale(t *testing.T) {
	// Arrange
	f := &paasv1beta1.Function{
		Spec: paasv1beta1.FunctionSpec{ActiveVersionRef: "fnv-1"},
		Status: paasv1beta1.FunctionStatus{Conditions: []metav1.Condition{{
			Type: paasv1beta1.ConditionFunctionReady, Status: metav1.ConditionFalse,
			Reason: "NoActiveVersion", Message: "no FunctionVersion is active",
		}}},
	}

	// Act
	got := functionStatus(f)

	// Assert
	assert.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, got.GetPhase())
	assert.Equal(t, "Pending", got.GetReason())
	assert.Empty(t, got.GetMessage())
}
