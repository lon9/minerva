package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelVolumeID labels a Volume with its own id (and the PVC the VolumeReconciler derives
	// from it) so they can be listed cheaply.
	LabelVolumeID = "paas.dev/volume-id"
	// LabelVolumeTaskID labels a Volume with the Task that owns it (ADR-0157). Absent when no Task does.
	LabelVolumeTaskID = "paas.dev/task-id"

	// VolumeFinalizer holds a Volume until the VolumeReconciler has seen its PVC go away, so
	// recreating a Volume under the same name never meets the old data.
	VolumeFinalizer = "paas.dev/volume"

	// ConditionVolumeReady is the only Volume condition type; the reason of a False Ready says
	// why (WaitingForFirstConsumer, Provisioning, ProvisioningFailed, Deleting).
	ConditionVolumeReady = "Ready"
)

// VolumePhase is the coarse lifecycle state of a Volume.
// +kubebuilder:validation:Enum=Pending;Bound;Failed;Deleting
type VolumePhase string

const (
	// VolumePhasePending covers a PVC that is not bound yet. With WaitForFirstConsumer that is
	// the normal state of a Volume no Pod has used, so it is not an error.
	VolumePhasePending  VolumePhase = "Pending"
	VolumePhaseBound    VolumePhase = "Bound"
	VolumePhaseFailed   VolumePhase = "Failed"
	VolumePhaseDeleting VolumePhase = "Deleting"
)

// VolumeAccessMode is how many nodes may mount a Volume for writing. It is fixed at creation:
// moving between the two means moving the data.
// +kubebuilder:validation:Enum=ReadWriteOnce;ReadWriteMany
type VolumeAccessMode string

const (
	VolumeAccessModeReadWriteOnce VolumeAccessMode = "ReadWriteOnce"
	VolumeAccessModeReadWriteMany VolumeAccessMode = "ReadWriteMany"
)

// VolumeSpec defines one volume in an Environment Namespace (ADR-0176). Project
// and Environment come from the labels (LabelProjectID, LabelEnvironmentID), as for Database.
// The StorageClass is the platform's one and is not a tenant field.
//
// +kubebuilder:validation:XValidation:rule="self.name == oldSelf.name",message="name is immutable"
type VolumeSpec struct {
	// Name identifies the Volume within its Environment: a DNS-1035 label of at most 40
	// characters. It cannot be changed after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`
	// AccessMode is ReadWriteOnce (one Application or Job) or ReadWriteMany (shared with
	// Workspaces, ADR-0176 stage 2). ReadWriteMany needs the platform's RWX StorageClass; without
	// it the Volume stays Pending with the reason RWXNotEnabled.
	// +kubebuilder:default=ReadWriteOnce
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="accessMode is immutable"
	// +optional
	AccessMode VolumeAccessMode `json:"accessMode,omitempty"`
	// SizeGB can only grow. The per-Volume and per-Environment limits are the platform's, set
	// by the Application Service, not by this schema. Growing needs a StorageClass that allows
	// volume expansion.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:XValidation:rule="self >= oldSelf",message="sizeGB can only grow"
	SizeGB int32 `json:"sizeGB"`
	// DeletionProtection is enforced by the Application Service, which refuses DeleteVolume
	// while it is true. Deleting the Project removes the Volume anyway. It is not omitempty: a false must reach the API server instead of being
	// replaced by the default.
	// +kubebuilder:default=true
	// +optional
	DeletionProtection bool `json:"deletionProtection"`
}

// VolumeStatus is the observed state of a Volume, written by the Orchestrator.
type VolumeStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Phase              VolumePhase        `json:"phase,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	// CapacityGB is the size the PVC has reached; it lags SizeGB while a resize is in flight.
	CapacityGB int32 `json:"capacityGB,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Volume is one persistent ReadWriteOnce volume in an Environment Namespace, realised as a
// PersistentVolumeClaim (ADR-0176).
type Volume struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   VolumeSpec   `json:"spec,omitempty"`
	Status VolumeStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// VolumeList contains a list of Volume.
type VolumeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Volume `json:"items"`
}

func init() {
	register(&Volume{}, &VolumeList{})
}
