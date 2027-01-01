package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// StorageCellState controls whether new Buckets may be assigned to a cell
// (ADR-0148).
type StorageCellState string

const (
	// StorageCellActive accepts new Buckets.
	StorageCellActive StorageCellState = "Active"
	// StorageCellReadOnly keeps existing Buckets but takes no new ones.
	StorageCellReadOnly StorageCellState = "ReadOnly"
	// StorageCellDraining is being emptied; takes no new Buckets.
	StorageCellDraining StorageCellState = "Draining"
)

// SecretReference points at a Secret holding the cell's credentials. The
// values themselves never appear in the CRD.
type StorageCellSecretRef struct {
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:MinLength=1
	Namespace string `json:"namespace"`
}

// StorageCellSpec describes one SeaweedFS the platform can place Buckets in.
type StorageCellSpec struct {
	// S3Endpoint is the in-platform S3 endpoint storage-controller manages
	// buckets through.
	// +kubebuilder:validation:MinLength=1
	S3Endpoint string `json:"s3Endpoint"`
	// STSEndpoint is the endpoint storage-admin calls AssumeRole on.
	// +kubebuilder:validation:MinLength=1
	STSEndpoint string `json:"stsEndpoint"`
	// PublicS3Endpoint is what tenants receive as s3_endpoint.
	// +kubebuilder:validation:MinLength=1
	PublicS3Endpoint string `json:"publicS3Endpoint"`
	// State gates new assignments; only Active cells receive Buckets.
	// +kubebuilder:validation:Enum=Active;ReadOnly;Draining
	// +kubebuilder:default=Active
	State StorageCellState `json:"state"`
	// Weight biases assignment: the cell with the lowest assigned/weight wins.
	// Zero is not allowed here; use state to stop assignments.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=1
	Weight int32 `json:"weight"`
	// CredentialsSecretRef names the Secret with the cell's admin key and STS
	// credentials. Each cell has its own keys (ADR-0148 Decision 7).
	CredentialsSecretRef StorageCellSecretRef `json:"credentialsSecretRef"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Cluster

// StorageCell is one SeaweedFS instance Buckets can be placed in. The
// metadata.name is the cell name stored in Bucket.status.cell.
type StorageCell struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec StorageCellSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true

// StorageCellList contains a list of StorageCell.
type StorageCellList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []StorageCell `json:"items"`
}

func init() {
	register(&StorageCell{}, &StorageCellList{})
}
