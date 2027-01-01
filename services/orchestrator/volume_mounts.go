package orchestrator

import (
	corev1 "k8s.io/api/core/v1"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
)

// volumeFSGroup is the group a mounted Volume is made writable by. Tenant containers run as a
// non-root user the platform does not choose, so the group, not the owner, grants the write.
const volumeFSGroup = 65532

// withVolumeFSGroup sets the pod-level group that lets a non-root container write a Volume.
// OnRootMismatch skips the recursive chown once the root of the volume already has the group,
// which keeps a restart of a large Volume fast.
func withVolumeFSGroup(sc *corev1.PodSecurityContext) {
	group := int64(volumeFSGroup)
	policy := corev1.FSGroupChangeOnRootMismatch
	sc.FSGroup = &group
	sc.FSGroupChangePolicy = &policy
}

// volumeMountsFor is the Pod volumes (one claim each) and the container mounts of mounts. The Pod
// volume is named after the Volume, whose object name is also its claim's.
func volumeMountsFor(mounts []paasv1beta1.VolumeMount) ([]corev1.Volume, []corev1.VolumeMount) {
	volumes := make([]corev1.Volume, 0, len(mounts))
	out := make([]corev1.VolumeMount, 0, len(mounts))
	for _, m := range mounts {
		volumes = append(volumes, corev1.Volume{
			Name:         m.VolumeRef,
			VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: m.VolumeRef}},
		})
		out = append(out, corev1.VolumeMount{Name: m.VolumeRef, MountPath: m.MountPath})
	}
	return volumes, out
}
