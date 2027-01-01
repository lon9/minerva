package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// WorkloadKindWorkspace is the LabelWorkloadKind value of a Workspace's Pod. The
	// Environment's allow policies leave these Pods out and its deny policies select them
	// (ADR-0161).
	WorkloadKindWorkspace = "workspace"

	// LabelWorkspaceNetwork is the Pod label carrying spec.network in lower case. The network
	// policies select on it, so admission keeps it unchangeable.
	LabelWorkspaceNetwork      = "paas.dev/workspace-network"
	WorkspaceNetworkLabelNone  = "none"
	WorkspaceNetworkLabelAllow = "internet"

	// LabelWorkspaceID is the Pod label naming its Workspace. The policies that open a workspace to
	// its Applications select on it (ADR-0174), so admission keeps it unchangeable.
	LabelWorkspaceID = "paas.dev/workspace-id"
	// LabelWorkspaceAccess is "true" on the Pod of a Workspace that has applicationAccess and is
	// absent otherwise. The Cilium egress deny leaves such a Pod to the allow policies of its own.
	LabelWorkspaceAccess     = "paas.dev/workspace-access"
	WorkspaceAccessLabelTrue = "true"

	// ConditionWorkspaceReady is the only Workspace condition type; the reason of a False Ready
	// says why (Provisioning, NetworkPolicyMissing, ImagePullFailed, PodLost, ...).
	ConditionWorkspaceReady = "Ready"
)

// WorkspaceNetwork is what a Workspace may reach.
// +kubebuilder:validation:Enum=None;Internet
type WorkspaceNetwork string

const (
	// WorkspaceNetworkNone denies all traffic, DNS included.
	WorkspaceNetworkNone WorkspaceNetwork = "None"
	// WorkspaceNetworkInternet opens egress to public addresses and DNS. Ingress stays denied.
	WorkspaceNetworkInternet WorkspaceNetwork = "Internet"
)

// WorkspacePlan is a fixed CPU/memory/disk tuple (workspace-design.md ch.8).
// +kubebuilder:validation:Enum=ws.small;ws.medium;ws.large
type WorkspacePlan string

const (
	WorkspacePlanSmall  WorkspacePlan = "ws.small"
	WorkspacePlanMedium WorkspacePlan = "ws.medium"
	WorkspacePlanLarge  WorkspacePlan = "ws.large"
)

// WorkspacePhase is the coarse lifecycle state of a Workspace.
// +kubebuilder:validation:Enum=Provisioning;Ready;Failed;Deleting
type WorkspacePhase string

const (
	WorkspacePhaseProvisioning WorkspacePhase = "Provisioning"
	WorkspacePhaseReady        WorkspacePhase = "Ready"
	WorkspacePhaseFailed       WorkspacePhase = "Failed"
	WorkspacePhaseDeleting     WorkspacePhase = "Deleting"
)

// WorkspaceSpec defines a place to run commands. Project and Environment come from the labels
// (LabelProjectID, LabelEnvironmentID). The Pod is created once and never re-created, so
// everything that shapes it is immutable.
//
// +kubebuilder:validation:XValidation:rule="self.name == oldSelf.name",message="name is immutable"
// +kubebuilder:validation:XValidation:rule="self.image == oldSelf.image",message="image is immutable"
// +kubebuilder:validation:XValidation:rule="self.plan == oldSelf.plan",message="plan is immutable"
// +kubebuilder:validation:XValidation:rule="self.network == oldSelf.network",message="network is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.applicationAccess) == has(oldSelf.applicationAccess) && (!has(self.applicationAccess) || self.applicationAccess == oldSelf.applicationAccess)",message="applicationAccess is immutable"
// +kubebuilder:validation:XValidation:rule="self.expireTime == oldSelf.expireTime",message="expireTime is immutable"
// +kubebuilder:validation:XValidation:rule="has(self.volumes) == has(oldSelf.volumes) && (!has(self.volumes) || self.volumes == oldSelf.volumes)",message="volumes is immutable"
type WorkspaceSpec struct {
	// Name identifies the Workspace within its Environment.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName,omitempty"`
	// Image is checked against the allowed images by workspace-admin, which writes this object.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string        `json:"image"`
	Plan  WorkspacePlan `json:"plan"`
	// +kubebuilder:default=None
	Network WorkspaceNetwork `json:"network,omitempty"`
	// ExpireTime is when the Workspace is deleted, with its files.
	ExpireTime metav1.Time `json:"expireTime"`
	// Volumes are the Volumes of the Environment shown to the Workspace (ADR-0176). workspace-admin
	// writes them after checking the caller may and builds every SubPath itself.
	// +kubebuilder:validation:MaxItems=4
	// +listType=atomic
	Volumes []WorkspaceVolumeMount `json:"volumes,omitempty"`
	// ApplicationAccess are the Applications of the Environment whose ports the Workspace may reach
	// (ADR-0174). workspace-admin writes them after checking the caller may and that each is there.
	// +kubebuilder:validation:MaxItems=4
	// +listType=atomic
	ApplicationAccess []WorkspaceApplicationAccess `json:"applicationAccess,omitempty"`
}

// WorkspaceApplicationAccess opens TCP ports of one Application to a Workspace (ADR-0174).
type WorkspaceApplicationAccess struct {
	// ApplicationRef is the name of the Application object (its id) in the same Namespace.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	ApplicationRef string `json:"applicationRef"`
	// Name is the Application's name, kept to show it back.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`
	// Ports are the TCP ports of the Application that may be reached.
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=4
	// +kubebuilder:validation:items:Minimum=1
	// +kubebuilder:validation:items:Maximum=65535
	// +listType=atomic
	Ports []int32 `json:"ports"`
}

// +kubebuilder:validation:XValidation:rule="self.mountPath.startsWith('/') && !self.mountPath.contains('..') && !self.mountPath.contains('//')",message="mountPath must be an absolute path without .. or //"
// +kubebuilder:validation:XValidation:rule="!['/', '/proc', '/sys', '/dev', '/etc', '/var/run'].exists(p, self.mountPath == p || self.mountPath.startsWith(p + '/'))",message="mountPath must not be /, /proc, /sys, /dev, /etc, /var/run or below them"
// WorkspaceVolumeMount shows one directory of a ReadWriteMany Volume at MountPath. The Volume
// itself is never mounted whole: SubPath keeps one Workspace out of the files of another.
type WorkspaceVolumeMount struct {
	// VolumeRef is the id of a Volume in the same Environment.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	VolumeRef string `json:"volumeRef"`
	// MountPath is an absolute path in the container.
	// +kubebuilder:validation:MinLength=2
	// +kubebuilder:validation:MaxLength=128
	MountPath string `json:"mountPath"`
	// SubPath is the directory of the Volume to show, relative to its root: tasks/<task_id>,
	// workspaces/<workspace_id> or shared. It never contains "..".
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=200
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('/') && !self.contains('..')",message="subPath must be relative and contain no .."
	SubPath string `json:"subPath"`
	// ReadOnly mounts the directory so that nothing can write to it.
	ReadOnly bool `json:"readOnly,omitempty"`
}

// WorkspaceStatus is the observed state of a Workspace, written by the Orchestrator.
type WorkspaceStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Phase              WorkspacePhase     `json:"phase,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	// PodUID is set once the Pod exists. A Workspace that has it and no Pod has lost its files,
	// and is Failed instead of getting an empty Pod under the same name.
	PodUID string `json:"podUID,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Network",type=string,JSONPath=`.spec.network`
// +kubebuilder:printcolumn:name="Expires",type=string,JSONPath=`.spec.expireTime`

// Workspace is an isolated Pod in an Environment Namespace in which commands are run (ADR-0161).
type Workspace struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   WorkspaceSpec   `json:"spec,omitempty"`
	Status WorkspaceStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// WorkspaceList is a list of Workspaces.
type WorkspaceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Workspace `json:"items"`
}

func init() {
	register(&Workspace{}, &WorkspaceList{})
}
