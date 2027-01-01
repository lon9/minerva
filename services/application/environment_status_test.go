package application_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	"github.com/lon9/minerva/services/application"
)

func envWithReady(status metav1.ConditionStatus, reason, message string) *paasv1beta1.Environment {
	return &paasv1beta1.Environment{Status: paasv1beta1.EnvironmentStatus{Conditions: []metav1.Condition{{
		Type: paasv1beta1.ConditionNamespaceReady, Status: status, Reason: reason, Message: message,
	}}}}
}

func TestEnvironmentStatus(t *testing.T) {
	now := metav1.Now()
	deleting := envWithReady(metav1.ConditionTrue, "Bootstrapped", "")
	deleting.DeletionTimestamp = &now

	tests := []struct {
		name       string
		env        *paasv1beta1.Environment
		wantPhase  commonv1.ResourcePhase
		wantReason string
	}{
		{"no CRD yet is provisioning, not unknown", nil, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "AwaitingProvisioning"},
		{"CRD without a condition is pending", &paasv1beta1.Environment{}, commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Pending"},
		{"ready namespace is available", envWithReady(metav1.ConditionTrue, "Bootstrapped", ""), commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Bootstrapped"},
		{"missing isolation policy is a failure", envWithReady(metav1.ConditionFalse, "IsolationMissing", "no VAP"), commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "IsolationMissing"},
		{"apply failure is a failure", envWithReady(metav1.ConditionFalse, "ApplyFailed", "boom"), commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "ApplyFailed"},
		{"namespace conflict is a failure", envWithReady(metav1.ConditionFalse, "NamespaceConflict", ""), commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "NamespaceConflict"},
		{"unknown false reason keeps moving", envWithReady(metav1.ConditionFalse, "Waiting", ""), commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Waiting"},
		{"deleting wins over ready", deleting, commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := application.EnvironmentStatus(tt.env)
			require.Equal(t, tt.wantPhase, got.GetPhase())
			require.Equal(t, tt.wantReason, got.GetReason())
		})
	}
}

func TestEnvironmentStatus_AwaitingProvisioningSaysWhatStartsIt(t *testing.T) {
	// Arrange: an Environment with no CRD, i.e. nothing was ever created in it.

	// Act
	got := application.EnvironmentStatus(nil)

	// Assert: the message names the action that ends the wait, not only the mechanism.
	for _, want := range []string{"Application", "Function", "Database"} {
		require.Contains(t, got.GetMessage(), want)
	}
}
