package orchestrator

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// addVolumeQuota adds, in place, one PVC and the requested size per Volume, on top of the
// tenant base (which allows no PVCs at all). A Volume is counted whether or not an Application
// is stopped or a Pod uses it: the claim exists as long as the Volume does, and a resume or a
// first use must not be refused by the quota. A growing Volume is counted at its new size.
func addVolumeQuota(hard corev1.ResourceList, vols []paasv1beta1.Volume) {
	for i := range vols {
		add(hard, corev1.ResourcePersistentVolumeClaims, *resource.NewQuantity(1, resource.DecimalSI))
		add(hard, corev1.ResourceRequestsStorage, volumeQuantity(vols[i].Spec.SizeGB))
	}
}
