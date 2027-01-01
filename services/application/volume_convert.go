package application

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/resourcestatus"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
)

func volumeToProto(v *VolumeView) *applicationv1.Volume {
	vol := &v.Volume
	return &applicationv1.Volume{
		VolumeId:           vol.Name,
		ProjectId:          vol.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:      vol.Labels[paasv1beta1.LabelEnvironmentID],
		Name:               vol.Spec.Name,
		DisplayName:        vol.Spec.DisplayName,
		SizeGb:             vol.Spec.SizeGB,
		DeletionProtection: vol.Spec.DeletionProtection,
		CapacityGb:         vol.Status.CapacityGB,
		Status:             volumeStatus(vol),
		UsedBy:             v.UsedBy,
		CreateTime:         timestamppb.New(vol.CreationTimestamp.Time),
		Etag:               etag.FromResourceVersion(vol.ResourceVersion),
		AccessMode:         accessModeToProto(vol.Spec.AccessMode),
		TaskId:             vol.Labels[paasv1beta1.LabelVolumeTaskID],
	}
}

// volumeStatus is DELETING while the finalizer holds the object, whatever its conditions say.
func volumeStatus(vol *paasv1beta1.Volume) *commonv1.ResourceStatus {
	if !vol.DeletionTimestamp.IsZero() {
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting", "")
	}
	return resourcestatus.FromConditions(vol.Status.Conditions, false)
}

func accessModeToProto(mode paasv1beta1.VolumeAccessMode) applicationv1.VolumeAccessMode {
	if mode == paasv1beta1.VolumeAccessModeReadWriteMany {
		return applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY
	}
	return applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_ONCE
}

// accessModeFromProto maps the request's mode; unspecified stays empty so the service defaults it.
// An enum value this server does not know is carried through as text so CreateVolume refuses it.
func accessModeFromProto(mode applicationv1.VolumeAccessMode) paasv1beta1.VolumeAccessMode {
	switch mode {
	case applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_UNSPECIFIED:
		return ""
	case applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_ONCE:
		return paasv1beta1.VolumeAccessModeReadWriteOnce
	case applicationv1.VolumeAccessMode_VOLUME_ACCESS_MODE_READ_WRITE_MANY:
		return paasv1beta1.VolumeAccessModeReadWriteMany
	default:
		return paasv1beta1.VolumeAccessMode(mode.String())
	}
}

// volumeMountsToProto and volumeMountsFromProto map the mounts of an Application or Job.
func volumeMountsToProto(mounts []paasv1beta1.VolumeMount) []*applicationv1.VolumeMount {
	if len(mounts) == 0 {
		return nil
	}
	out := make([]*applicationv1.VolumeMount, len(mounts))
	for i, m := range mounts {
		out[i] = &applicationv1.VolumeMount{VolumeId: m.VolumeRef, MountPath: m.MountPath}
	}
	return out
}

func volumeMountsFromProto(mounts []*applicationv1.VolumeMount) []paasv1beta1.VolumeMount {
	if len(mounts) == 0 {
		return nil
	}
	out := make([]paasv1beta1.VolumeMount, len(mounts))
	for i, m := range mounts {
		out[i] = paasv1beta1.VolumeMount{VolumeRef: m.GetVolumeId(), MountPath: m.GetMountPath()}
	}
	return out
}
