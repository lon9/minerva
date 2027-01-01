package application

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func TestVolumeToProto_ReportsDeletingWhileTheVolumeIsBeingRemoved(t *testing.T) {
	// Arrange
	now := metav1.Now()
	view := &VolumeView{Volume: paasv1beta1.Volume{ObjectMeta: metav1.ObjectMeta{DeletionTimestamp: &now}}}

	// Act
	got := volumeToProto(view)

	// Assert
	if phase := got.GetStatus().GetPhase(); phase != commonv1.ResourcePhase_RESOURCE_PHASE_DELETING {
		t.Errorf("phase = %v, want DELETING", phase)
	}
}
