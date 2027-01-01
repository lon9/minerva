package storage

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/resourcestatus"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	storagev1 "github.com/lon9/minerva/proto/paas/storage/v1"
)

func bucketToProto(b *paasv1beta1.Bucket) *storagev1.Bucket {
	out := &storagev1.Bucket{
		ProjectId:         b.Spec.ProjectID,
		Name:              b.Name,
		EnvironmentRef:    b.Spec.EnvironmentRef,
		TaskId:            b.Labels[labelTaskID],
		PhysicalName:      b.Status.PhysicalName,
		VersioningEnabled: b.Status.VersioningEnabled,
		CreateTime:        timestamppb.New(b.CreationTimestamp.Time),
		Status:            bucketStatus(b),
		Labels:            managedlabel.Extract(b.Labels),
		Etag:              BucketETag(b),
	}
	if b.Spec.DeletionRequestedAt != nil {
		out.DeleteRequestTime = timestamppb.New(b.Spec.DeletionRequestedAt.Time)
	}
	for _, c := range b.Status.Conditions {
		out.Conditions = append(out.Conditions, &storagev1.BucketCondition{
			Type: c.Type, Status: string(c.Status), Reason: c.Reason, Message: c.Message,
		})
	}
	return out
}

// bucketStatus derives the common status (ADR-0136): a Bucket whose deletion
// was requested is DELETING (it can still be restored within the grace period),
// otherwise it follows its Ready condition.
func bucketStatus(b *paasv1beta1.Bucket) *commonv1.ResourceStatus {
	if b.Spec.DeletionRequestedAt != nil || !b.DeletionTimestamp.IsZero() {
		return resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "DeletionRequested", "")
	}
	return resourcestatus.FromConditions(b.Status.Conditions, false)
}
