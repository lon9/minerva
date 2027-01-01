package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelProjectID labels an Environment (and its Namespace) with the owning project.
	LabelProjectID = "paas.dev/project-id"

	// ConditionNamespaceReady is the Environment condition reporting Namespace bootstrap.
	ConditionNamespaceReady = "NamespaceReady"

	// EnvironmentFinalizer holds an Environment until the EnvironmentReconciler has
	// asked for its Namespace to be deleted (ADR-0068: Namespace is removed immediately).
	EnvironmentFinalizer = "paas.dev/environment-cleanup"
)

// EnvironmentQuota overrides the platform-default ResourceQuota (ADR-0081).
// Unset fields fall back to the platform default. Only operators may set it.
type EnvironmentQuota struct {
	RequestsCPU              string `json:"requestsCPU,omitempty"`
	RequestsMemory           string `json:"requestsMemory,omitempty"`
	LimitsCPU                string `json:"limitsCPU,omitempty"`
	LimitsMemory             string `json:"limitsMemory,omitempty"`
	RequestsEphemeralStorage string `json:"requestsEphemeralStorage,omitempty"`
	LimitsEphemeralStorage   string `json:"limitsEphemeralStorage,omitempty"`
	// +kubebuilder:validation:Minimum=0
	Pods *int32 `json:"pods,omitempty"`
	// +kubebuilder:validation:Minimum=0
	Services *int32 `json:"services,omitempty"`
	// +kubebuilder:validation:Minimum=0
	Secrets *int32 `json:"secrets,omitempty"`
	// +kubebuilder:validation:Minimum=0
	ConfigMaps *int32 `json:"configMaps,omitempty"`
}

// EnvironmentSpec defines the desired state of Environment.
type EnvironmentSpec struct {
	// +kubebuilder:validation:MinLength=1
	ProjectID string `json:"projectID"`
	// +kubebuilder:validation:MinLength=1
	EnvironmentID string            `json:"environmentID"`
	Quota         *EnvironmentQuota `json:"quota,omitempty"`
	// AutoActivate switches webhook-originated Releases to activeReleaseRef automatically (ADR-0084).
	AutoActivate bool `json:"autoActivate,omitempty"`
	// Suspended stops every Application, Function and Job in the Environment's Namespace while it
	// is true (DES-20). Project Service sets it when a Project's deletion is requested and clears
	// it on undelete. It overrides each workload's own state in memory only: a workload the user
	// suspended stays suspended after the Environment resumes.
	Suspended bool `json:"suspended,omitempty"`
}

// EnvironmentStatus defines the observed state of Environment.
type EnvironmentStatus struct {
	NamespaceCreated bool               `json:"namespaceCreated,omitempty"`
	Conditions       []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster

// Environment is the cluster-scoped record that bootstraps one env-<environment_id> Namespace.
type Environment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   EnvironmentSpec   `json:"spec,omitempty"`
	Status EnvironmentStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// EnvironmentList contains a list of Environment.
type EnvironmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Environment `json:"items"`
}

// NamespaceName returns the Namespace an Environment maps to (design 3.0).
func NamespaceName(environmentID string) string { return "env-" + environmentID }

func init() {
	register(&Environment{}, &EnvironmentList{})
}
