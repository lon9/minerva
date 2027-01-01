package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelKVID labels a KVStore with its own id (and the objects the KVStoreReconciler
	// derives from it) so they can be listed cheaply.
	LabelKVID = "paas.dev/kv-id"

	// WorkloadKindKV is the LabelWorkloadKind value of a KVStore's Pods. Like database it is
	// excluded from the require-gvisor-runtimeclass policy (ADR-0154 Decision 13).
	WorkloadKindKV = "kv"

	// AnnotationKVCredentialsGeneration is the Pod template annotation that carries
	// spec.credentialsGeneration.
	AnnotationKVCredentialsGeneration = "paas.dev/kv-credentials-generation"

	// KVUserName is the one ACL user tenants connect as; the default user is disabled.
	KVUserName = "app"

	// KVStoreFinalizer holds a KVStore until the KVStoreReconciler has seen its Deployment and
	// Pods go away, so a KVStore recreated under the same name never meets the old Pod.
	KVStoreFinalizer = "paas.dev/kv"

	// ConditionKVReady is the only KVStore condition type; the reason of a False Ready says why
	// (Provisioning, Updating, Stopping, Starting, Stopped, DeploymentFailed, Deleting).
	ConditionKVReady = "Ready"
)

// KVPlan is a fixed maxmemory/CPU/maxclients tuple (kv-service-design.md ch.4).
// +kubebuilder:validation:Enum=kv.nano;kv.small;kv.medium
type KVPlan string

const (
	KVPlanNano   KVPlan = "kv.nano"
	KVPlanSmall  KVPlan = "kv.small"
	KVPlanMedium KVPlan = "kv.medium"
)

// KVEvictionPolicy is Valkey's maxmemory-policy. Only these three are offered (ADR-0154).
// +kubebuilder:validation:Enum=allkeys-lru;volatile-lru;noeviction
type KVEvictionPolicy string

const (
	KVEvictionAllKeysLRU  KVEvictionPolicy = "allkeys-lru"
	KVEvictionVolatileLRU KVEvictionPolicy = "volatile-lru"
	KVEvictionNoEviction  KVEvictionPolicy = "noeviction"
)

// KVPersistence is how a KVStore keeps its data. v1 has None only: a restart, stop or plan
// change empties the store. More values are added by a later ADR without breaking the API.
// +kubebuilder:validation:Enum=None
type KVPersistence string

const KVPersistenceNone KVPersistence = "None"

// KVPhase is the coarse lifecycle state of a KVStore.
// +kubebuilder:validation:Enum=Provisioning;Ready;Updating;Stopped;Failed;Deleting
type KVPhase string

const (
	KVPhaseProvisioning KVPhase = "Provisioning"
	KVPhaseReady        KVPhase = "Ready"
	// KVPhaseUpdating covers a Pod re-creation after a plan or eviction change, and a stop or
	// start in flight.
	KVPhaseUpdating KVPhase = "Updating"
	KVPhaseStopped  KVPhase = "Stopped"
	KVPhaseFailed   KVPhase = "Failed"
	KVPhaseDeleting KVPhase = "Deleting"
)

// KVStoreSpec defines a managed Valkey instance. Project and Environment come from the
// labels (LabelProjectID, LabelEnvironmentID), as for Database.
//
// +kubebuilder:validation:XValidation:rule="self.name == oldSelf.name",message="name is immutable"
type KVStoreSpec struct {
	// Name identifies the KVStore within its Environment: a DNS-1035 label of at most 40
	// characters, and the name of its Service. It cannot be changed after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`
	Plan        KVPlan `json:"plan"`
	// +kubebuilder:default=allkeys-lru
	EvictionPolicy KVEvictionPolicy `json:"evictionPolicy,omitempty"`
	// +kubebuilder:default=None
	Persistence KVPersistence `json:"persistence,omitempty"`
	// Suspended removes the Pod (replicas 0). With persistence None the store is empty on resume.
	Suspended bool `json:"suspended,omitempty"`
	// CredentialsGeneration counts password rotations. kv-admin bumps it after it has rewritten
	// the Secrets; it reaches the Pod template, so the Pod restarts and reads the new ACL file
	// (Valkey does not reload it by itself). Nothing secret is stored here.
	// +kubebuilder:validation:Minimum=0
	CredentialsGeneration int64 `json:"credentialsGeneration,omitempty"`
}

// KVEndpoint is the in-cluster Service of a KVStore.
type KVEndpoint struct {
	Host string `json:"host"`
	Port int32  `json:"port"`
}

// KVStoreStatus is the observed state of a KVStore, written by the Orchestrator.
type KVStoreStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Phase              KVPhase            `json:"phase,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	Endpoint           *KVEndpoint        `json:"endpoint,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// KVStore is one dedicated Valkey instance in an Environment Namespace, realised as a
// Deployment (replicas 0 or 1, Recreate) with a Service and connection Secrets (ADR-0154).
type KVStore struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   KVStoreSpec   `json:"spec,omitempty"`
	Status KVStoreStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// KVStoreList contains a list of KVStore.
type KVStoreList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []KVStore `json:"items"`
}

func init() {
	register(&KVStore{}, &KVStoreList{})
}
