package resourcestatus

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestCondition_returnsTheMatchingTypeOrNil(t *testing.T) {
	conds := []metav1.Condition{{Type: "A", Reason: "ra"}, {Type: "B", Reason: "rb"}}

	require.Equal(t, "rb", Condition(conds, "B").Reason)
	require.Nil(t, Condition(conds, "C"))
}

func TestReasonOrDefault_fallsBackOnlyWhenEmpty(t *testing.T) {
	require.Equal(t, "Failed", ReasonOrDefault("", "Failed"))
	require.Equal(t, "QuotaExceeded", ReasonOrDefault("QuotaExceeded", "Failed"))
}

func TestNew_setsPhaseReasonAndMessage(t *testing.T) {
	s := New(commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "r", "m")

	require.Equal(t, commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, s.GetPhase())
	require.Equal(t, "r", s.GetReason())
	require.Equal(t, "m", s.GetMessage())
}

func TestFromConditions(t *testing.T) {
	ready := func(status metav1.ConditionStatus, reason string) metav1.Condition {
		return metav1.Condition{Type: "Ready", Status: status, Reason: reason, Message: "m"}
	}
	degraded := metav1.Condition{Type: "Degraded", Status: metav1.ConditionTrue, Reason: "CrashLoop", Message: "boom"}
	cases := []struct {
		name       string
		conds      []metav1.Condition
		suspended  bool
		wantPhase  commonv1.ResourcePhase
		wantReason string
	}{
		{"suspended wins over everything", []metav1.Condition{degraded, ready(metav1.ConditionTrue, "")}, true, commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Suspended"},
		{"degraded is a failure with the controller's reason", []metav1.Condition{ready(metav1.ConditionFalse, "x"), degraded}, false, commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "CrashLoop"},
		{"no Ready condition yet is pending, never available", nil, false, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Pending"},
		{"Ready=True is available", []metav1.Condition{ready(metav1.ConditionTrue, "")}, false, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Ready"},
		{"Ready=False keeps the reason and stays in progress", []metav1.Condition{ready(metav1.ConditionFalse, "RollingOut")}, false, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "RollingOut"},
		{"nothing deployed is settled, not in progress", []metav1.Condition{ready(metav1.ConditionFalse, "NoActiveRelease")}, false, commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "NoActiveRelease"},
		{"a Degraded=False condition is not a failure", []metav1.Condition{{Type: "Degraded", Status: metav1.ConditionFalse}, ready(metav1.ConditionTrue, "")}, false, commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Ready"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := FromConditions(tc.conds, tc.suspended)

			require.Equal(t, tc.wantPhase, got.GetPhase())
			require.Equal(t, tc.wantReason, got.GetReason())
		})
	}
}
