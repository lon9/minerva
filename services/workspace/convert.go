package workspace

import (
	"strconv"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"
	apimeta "k8s.io/apimachinery/pkg/api/meta"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

var phaseToProtoEnum = map[paasv1beta1.WorkspacePhase]commonv1.ResourcePhase{
	paasv1beta1.WorkspacePhaseProvisioning: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
	paasv1beta1.WorkspacePhaseReady:        commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE,
	paasv1beta1.WorkspacePhaseFailed:       commonv1.ResourcePhase_RESOURCE_PHASE_FAILED,
	paasv1beta1.WorkspacePhaseDeleting:     commonv1.ResourcePhase_RESOURCE_PHASE_DELETING,
}

var planToProtoEnum = map[paasv1beta1.WorkspacePlan]workspacev1.WorkspacePlan{
	paasv1beta1.WorkspacePlanSmall:  workspacev1.WorkspacePlan_WORKSPACE_PLAN_SMALL,
	paasv1beta1.WorkspacePlanMedium: workspacev1.WorkspacePlan_WORKSPACE_PLAN_MEDIUM,
	paasv1beta1.WorkspacePlanLarge:  workspacev1.WorkspacePlan_WORKSPACE_PLAN_LARGE,
}

var networkToProtoEnum = map[paasv1beta1.WorkspaceNetwork]workspacev1.WorkspaceNetwork{
	paasv1beta1.WorkspaceNetworkNone:     workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_NONE,
	paasv1beta1.WorkspaceNetworkInternet: workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_INTERNET,
}

// planFromProto maps the wire enum to the CRD plan; UNSPECIFIED takes the default.
func planFromProto(plan workspacev1.WorkspacePlan) (paasv1beta1.WorkspacePlan, error) {
	if plan == workspacev1.WorkspacePlan_WORKSPACE_PLAN_UNSPECIFIED {
		return "", nil
	}
	for crd, wire := range planToProtoEnum {
		if wire == plan {
			return crd, nil
		}
	}
	return "", invalidArgument("plan %d is not a known plan", plan)
}

// networkFromProto maps the wire enum to the CRD network; UNSPECIFIED is NONE. An unknown value
// is refused rather than read as either.
func networkFromProto(network workspacev1.WorkspaceNetwork) (paasv1beta1.WorkspaceNetwork, error) {
	if network == workspacev1.WorkspaceNetwork_WORKSPACE_NETWORK_UNSPECIFIED {
		return paasv1beta1.WorkspaceNetworkNone, nil
	}
	for crd, wire := range networkToProtoEnum {
		if wire == network {
			return crd, nil
		}
	}
	return "", invalidArgument("network %d is not a known network", network)
}

func statusToProto(ws *paasv1beta1.Workspace) *commonv1.ResourceStatus {
	if !ws.DeletionTimestamp.IsZero() {
		return &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, Reason: "Deleting"}
	}
	if ws.Status.Phase == "" {
		// Just created: the Orchestrator has not written a status yet.
		return &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, Reason: "Provisioning"}
	}
	st := &commonv1.ResourceStatus{Phase: phaseToProtoEnum[ws.Status.Phase]}
	if ready := apimeta.FindStatusCondition(ws.Status.Conditions, paasv1beta1.ConditionWorkspaceReady); ready != nil {
		st.Reason, st.Message = ready.Reason, ready.Message
	}
	return st
}

func toProto(ws *paasv1beta1.Workspace) *workspacev1.Workspace {
	network := ws.Spec.Network
	if network == "" {
		network = paasv1beta1.WorkspaceNetworkNone
	}
	out := &workspacev1.Workspace{
		WorkspaceId:   ws.Name,
		ProjectId:     ws.Labels[paasv1beta1.LabelProjectID],
		EnvironmentId: ws.Labels[paasv1beta1.LabelEnvironmentID],
		Name:          ws.Spec.Name,
		DisplayName:   ws.Spec.DisplayName,
		Image:         ws.Spec.Image,
		Plan:          planToProtoEnum[ws.Spec.Plan],
		Network:       networkToProtoEnum[network],
		Status:        statusToProto(ws),
		ExpireTime:    timestamppb.New(ws.Spec.ExpireTime.Time),
	}
	out.Volumes = volumesToProto(ws.Spec.Volumes)
	out.ApplicationAccess = accessToProto(ws.Spec.ApplicationAccess)
	if !ws.CreationTimestamp.IsZero() {
		out.CreateTime = timestamppb.New(ws.CreationTimestamp.Time)
	}
	return out
}

// volumesFromProto maps the request's Volumes; the directories are chosen by the service.
func volumesFromProto(in []*workspacev1.WorkspaceVolume) []VolumeMountInput {
	out := make([]VolumeMountInput, len(in))
	for i, v := range in {
		out[i] = VolumeMountInput{VolumeID: v.GetVolumeId(), MountPath: v.GetMountPath(), SharedMountPath: v.GetSharedMountPath()}
	}
	return out
}

// volumesToProto folds the CRD mounts back into one entry per Volume.
func volumesToProto(mounts []paasv1beta1.WorkspaceVolumeMount) []*workspacev1.WorkspaceVolume {
	var out []*workspacev1.WorkspaceVolume
	index := map[string]int{}
	for _, m := range mounts {
		i, ok := index[m.VolumeRef]
		if !ok {
			i = len(out)
			index[m.VolumeRef] = i
			out = append(out, &workspacev1.WorkspaceVolume{VolumeId: m.VolumeRef})
		}
		if m.ReadOnly {
			out[i].SharedMountPath = m.MountPath
		} else {
			out[i].MountPath = m.MountPath
		}
	}
	return out
}

// volumeAuditList names the Volumes of a workspace for the audit log.
func volumeAuditList(mounts []paasv1beta1.WorkspaceVolumeMount) string {
	var ids []string
	for _, v := range volumesToProto(mounts) {
		ids = append(ids, v.GetVolumeId())
	}
	return strings.Join(ids, ",")
}

// accessFromProto maps the request's application_access.
func accessFromProto(in []*workspacev1.WorkspaceApplicationAccess) []ApplicationAccessInput {
	out := make([]ApplicationAccessInput, len(in))
	for i, a := range in {
		out[i] = ApplicationAccessInput{Application: a.GetApplication(), Ports: a.GetPorts()}
	}
	return out
}

func accessToProto(in []paasv1beta1.WorkspaceApplicationAccess) []*workspacev1.WorkspaceApplicationAccess {
	var out []*workspacev1.WorkspaceApplicationAccess
	for _, a := range in {
		out = append(out, &workspacev1.WorkspaceApplicationAccess{Application: a.Name, Ports: a.Ports})
	}
	return out
}

// accessAuditList is "name:port,port;name:port" for the audit event.
func accessAuditList(in []paasv1beta1.WorkspaceApplicationAccess) string {
	var parts []string
	for _, a := range in {
		ports := make([]string, len(a.Ports))
		for i, p := range a.Ports {
			ports[i] = strconv.Itoa(int(p))
		}
		parts = append(parts, a.Name+":"+strings.Join(ports, ","))
	}
	return strings.Join(parts, ";")
}
