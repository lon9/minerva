package kv

import (
	"google.golang.org/protobuf/types/known/timestamppb"
	apimeta "k8s.io/apimachinery/pkg/api/meta"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	kvv1 "github.com/lon9/minerva/proto/paas/kv/v1"
)

// phaseToProtoEnum maps the CRD phase to the common phase (ADR-0136); the finer distinction
// (Provisioning, Updating, Stopping, ...) stays in status.reason.
var phaseToProtoEnum = map[paasv1beta1.KVPhase]commonv1.ResourcePhase{
	paasv1beta1.KVPhaseProvisioning: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	paasv1beta1.KVPhaseReady:        commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	paasv1beta1.KVPhaseUpdating:     commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	paasv1beta1.KVPhaseStopped:      commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED,
	paasv1beta1.KVPhaseFailed:       commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
	paasv1beta1.KVPhaseDeleting:     commonv1.ResourcePhase_RESOURCE_PHASE_DELETING,
}

func phaseToProto(kv *paasv1beta1.KVStore) commonv1.ResourcePhase {
	if kv.DeletionTimestamp != nil {
		return commonv1.ResourcePhase_RESOURCE_PHASE_DELETING
	}
	if kv.Status.Phase == "" {
		// Just created: the Orchestrator has not written a status yet.
		return commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS
	}
	return phaseToProtoEnum[kv.Status.Phase]
}

func kvToProto(kv *paasv1beta1.KVStore) *kvv1.KVStore {
	out := &kvv1.KVStore{
		KvStoreId:      kv.Name,
		Name:           kv.Spec.Name,
		Etag:           etag.FromResourceVersion(kv.ResourceVersion),
		ProjectId:      kv.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId:  kv.Labels[paasv1beta1.LabelEnvironmentID],
		DisplayName:    kv.Spec.DisplayName,
		Plan:           planToProtoEnum[kv.Spec.Plan],
		EvictionPolicy: evictionToProtoEnum[kv.Spec.EvictionPolicy],
		Suspended:      kv.Spec.Suspended,
		Status:         statusToProto(kv),
		Labels:         managedlabel.Extract(kv.Labels),
	}
	if !kv.CreationTimestamp.IsZero() {
		out.CreateTime = timestamppb.New(kv.CreationTimestamp.Time)
	}
	return out
}

func statusToProto(kv *paasv1beta1.KVStore) *kvv1.KVStatus {
	st := &kvv1.KVStatus{Phase: phaseToProto(kv)}
	if ready := apimeta.FindStatusCondition(kv.Status.Conditions, paasv1beta1.ConditionKVReady); ready != nil {
		st.Reason, st.Message = ready.Reason, ready.Message
	}
	if ep := kv.Status.Endpoint; ep != nil {
		st.Endpoint = &kvv1.KVEndpoint{Host: ep.Host, Port: ep.Port}
	}
	return st
}
