package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// BucketFinalizer holds a Bucket until storage-controller has purged the
	// bucket in SeaweedFS (ADR-0072).
	BucketFinalizer = "paas.dev/bucket-purge"

	// ConditionBucketReady is the Bucket condition storage-controller sets once
	// the physical bucket exists with versioning enabled.
	ConditionBucketReady = "Ready"

	// DefaultStorageCell is the storage cell every Bucket is placed in until
	// more than one cell exists (ADR-0148).
	DefaultStorageCell = "default"
)

// BucketSpec defines the desired state of a Bucket. The Bucket's
// metadata.name is the tenant-chosen name, unique within the project's
// storage Namespace.
type BucketSpec struct {
	// ProjectID is the owning project; it never changes.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="projectID is immutable"
	ProjectID string `json:"projectID"`

	// DeletionRequestedAt marks a soft delete; unset means the bucket is live.
	// storage-controller purges it once the grace period has elapsed (ADR-0072).
	DeletionRequestedAt *metav1.Time `json:"deletionRequestedAt,omitempty"`

	// EnvironmentRef is optional metadata naming the consuming Environment. It
	// does not affect the lifecycle.
	EnvironmentRef string `json:"environmentRef,omitempty"`
}

// BucketStatus is the observed state of a Bucket, written by storage-controller.
// The rule sits on the struct, not on cell: clearing cell drops the field, and a
// transition rule on a missing field is never evaluated.
// +kubebuilder:validation:XValidation:rule="!has(oldSelf.cell) || (has(self.cell) && self.cell == oldSelf.cell)",message="cell is immutable once set"
type BucketStatus struct {
	// PhysicalName is the bucket name in SeaweedFS, "bkt-<metadata.uid>".
	PhysicalName string `json:"physicalName,omitempty"`
	// Cell names the storage cell (SeaweedFS) holding the bucket (ADR-0148).
	Cell              string             `json:"cell,omitempty"`
	VersioningEnabled bool               `json:"versioningEnabled,omitempty"`
	Conditions        []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Bucket is a tenant object-storage bucket backed by SeaweedFS.
type Bucket struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   BucketSpec   `json:"spec,omitempty"`
	Status BucketStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// BucketList contains a list of Bucket.
type BucketList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Bucket `json:"items"`
}

func init() {
	register(&Bucket{}, &BucketList{})
}
