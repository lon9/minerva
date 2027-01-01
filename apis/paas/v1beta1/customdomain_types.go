package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// ConditionRouteReady is set once the per-domain IngressRoute exists and
	// points at the target's current backend.
	ConditionRouteReady = "RouteReady"

	// ConditionCertificateReady is set once cert-manager has issued the
	// domain's certificate.
	ConditionCertificateReady = "CertificateReady"
)

// CustomDomainSpec defines the desired state of a CustomDomain. routing-admin
// only writes a CustomDomain after the claim has passed DNS verification
// (ADR-0104); unverified claims live in Postgres alone.
type CustomDomainSpec struct {
	// ProjectID is the owning project; it never changes.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="projectID is immutable"
	ProjectID string `json:"projectID"`

	// Hostname is the verified, normalized (lowercase, punycode) hostname. The
	// character set is restricted again here because the value is embedded in
	// a Traefik Host(`...`) rule (defense in depth behind routing-admin's own
	// validation).
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="hostname is immutable"
	Hostname string `json:"hostname"`

	// TargetRef names the Application or Function, in the same Namespace, that
	// serves the domain.
	TargetRef CustomDomainTargetRef `json:"targetRef"`
}

const (
	CustomDomainTargetApplication = "Application"
	CustomDomainTargetFunction    = "Function"
)

// CustomDomainTargetRef points at the workload behind a custom domain.
type CustomDomainTargetRef struct {
	// +kubebuilder:validation:Enum=Application;Function
	Kind string `json:"kind"`
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
}

// CustomDomainCertificate is the observed state of the domain's certificate.
type CustomDomainCertificate struct {
	IssuedAt *metav1.Time `json:"issuedAt,omitempty"`
	NotAfter *metav1.Time `json:"notAfter,omitempty"`
}

// CustomDomainStatus is the observed state of a CustomDomain, written by
// routing-controller.
type CustomDomainStatus struct {
	ObservedGeneration int64                    `json:"observedGeneration,omitempty"`
	Conditions         []metav1.Condition       `json:"conditions,omitempty"`
	Certificate        *CustomDomainCertificate `json:"certificate,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// CustomDomain binds a verified tenant-owned hostname to an Application or Function.
type CustomDomain struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CustomDomainSpec   `json:"spec,omitempty"`
	Status CustomDomainStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// CustomDomainList contains a list of CustomDomain.
type CustomDomainList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []CustomDomain `json:"items"`
}

func init() {
	register(&CustomDomain{}, &CustomDomainList{})
}
