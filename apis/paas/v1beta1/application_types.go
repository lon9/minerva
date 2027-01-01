package v1beta1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelEnvironmentID labels Namespace-scoped resources with their environment (ADR-0082).
	LabelEnvironmentID = "paas.dev/environment-id"
	// LabelName holds spec.name so the Applications of an Environment can be
	// selected by name (ADR-0130). It is set at creation and never changes.
	LabelName = "paas.dev/name"
	// LabelHostname holds the Application's default hostname without the apps
	// domain (`<name>-<hash>`, at most 47 characters, so it fits a label value).
	// The full hostname is this value plus "." plus PLATFORM_APPS_BASE_DOMAIN
	// (ADR-0080). It is unset for a worker, which has no hostname.
	LabelHostname = "paas.dev/hostname"

	// ConditionReady / ConditionDegraded are the Application conditions.
	ConditionReady    = "Ready"
	ConditionDegraded = "Degraded"
	// ConditionSuspended is True while spec.suspended has the Application stopped (ADR-0086).
	ConditionSuspended = "Suspended"
)

// ApplicationKind is what an Application runs (ADR-0085).
// +kubebuilder:validation:Enum=Web;Worker
type ApplicationKind string

const (
	// ApplicationKindWeb is exposed over HTTP: Service, IngressRoute, default
	// hostname and (optionally) a canary rollout.
	ApplicationKindWeb ApplicationKind = "Web"
	// ApplicationKindWorker runs unexposed (e.g. a queue consumer): only the
	// Deployment, ServiceAccount and HPA are created.
	ApplicationKindWorker ApplicationKind = "Worker"
)

// ScalingMetric is the resource the HPA scales on. v1 supports these two only.
// +kubebuilder:validation:Enum=CPU;Memory
type ScalingMetric string

const (
	ScalingMetricCPU    ScalingMetric = "CPU"
	ScalingMetricMemory ScalingMetric = "Memory"
)

// ScalingPolicy is the Application's autoscaling policy.
// +kubebuilder:validation:XValidation:rule="self.minReplicas <= self.maxReplicas",message="minReplicas must not exceed maxReplicas"
type ScalingPolicy struct {
	// +kubebuilder:validation:Minimum=1
	MinReplicas int32 `json:"minReplicas"`
	// +kubebuilder:validation:Minimum=1
	MaxReplicas int32         `json:"maxReplicas"`
	Metric      ScalingMetric `json:"metric,omitempty"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	TargetUtilization int32 `json:"targetUtilization,omitempty"`
}

// ResourceSpec are the per-replica CPU/memory requests and limits.
type ResourceSpec struct {
	Requests corev1.ResourceList `json:"requests,omitempty"`
	Limits   corev1.ResourceList `json:"limits,omitempty"`
}

// AutoBuildSpec turns pushes to a Git branch into Builds (ADR-0084). The
// webhook receiver builds only when the pushed branch equals Branch. A
// successful webhook Build then yields a new Release cloned from the latest one.
type AutoBuildSpec struct {
	Enabled bool `json:"enabled"`
	// URL is the Git repository to clone (https or ssh). A push payload's own
	// repository URL is never trusted for this.
	// +kubebuilder:validation:MinLength=1
	URL string `json:"url"`
	// Builder is the build tool for the webhook Builds; empty means buildpacks.
	Builder Builder `json:"builder,omitempty"`
	// Branch is the branch whose pushes trigger a Build.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	Branch string `json:"branch"`
	// CredentialRef names the GitCredential used to clone, if the repository is private.
	CredentialRef string `json:"credentialRef,omitempty"`
	// ContextDir is the directory inside the repository that webhook Builds
	// build; empty means the repository root.
	// +kubebuilder:validation:MaxLength=255
	ContextDir string `json:"contextDir,omitempty"`
	// DockerfilePath is the Dockerfile webhook Builds build, as a path from the
	// repository root; empty means <ContextDir>/Dockerfile. It needs the
	// buildkit builder.
	// +kubebuilder:validation:MaxLength=255
	DockerfilePath string `json:"dockerfilePath,omitempty"`
}

// ApplicationAuth is how an Application's public endpoint authenticates callers (ADR-0122).
// +kubebuilder:validation:Enum=IAM;Public
type ApplicationAuth string

const (
	// ApplicationAuthIAM requires a Bearer token holding application.applications.invoke.
	ApplicationAuthIAM ApplicationAuth = "IAM"
	// ApplicationAuthPublic is unauthenticated and must be chosen explicitly.
	ApplicationAuthPublic ApplicationAuth = "Public"
)

// ApplicationAccess configures who may call the public endpoint (kind=web only).
type ApplicationAccess struct {
	// +kubebuilder:default=IAM
	Auth ApplicationAuth `json:"auth,omitempty"`
}

// VolumeMount mounts a Volume of the same Environment into the Application's container
// (ADR-0176).
// +kubebuilder:validation:XValidation:rule="self.mountPath.startsWith('/') && !self.mountPath.contains('..') && !self.mountPath.contains('//')",message="mountPath must be an absolute path without .. or //"
// +kubebuilder:validation:XValidation:rule="!['/', '/proc', '/sys', '/dev', '/etc', '/var/run'].exists(p, self.mountPath == p || self.mountPath.startsWith(p + '/'))",message="mountPath must not be /, /proc, /sys, /dev, /etc, /var/run or below them"
type VolumeMount struct {
	// VolumeRef names the Volume in the same Namespace.
	// +kubebuilder:validation:MinLength=1
	VolumeRef string `json:"volumeRef"`
	// MountPath is where the Volume appears in the container.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	MountPath string `json:"mountPath"`
	// AccessMode is the Volume's, copied by the application service: the rules of an Application
	// cannot read the Volume. It never changes, as the Volume's does not. Empty counts as
	// ReadWriteOnce (ADR-0191).
	AccessMode VolumeAccessMode `json:"accessMode,omitempty"`
}

// ApplicationSpec defines the desired state of Application.
// +kubebuilder:validation:XValidation:rule="self.name == oldSelf.name",message="name is immutable"
// +kubebuilder:validation:XValidation:rule="self.kind == oldSelf.kind",message="kind is immutable"
// +kubebuilder:validation:XValidation:rule="!has(self.volumes) || self.volumes.all(v, has(v.accessMode) && v.accessMode == 'ReadWriteMany') || !has(self.scaling) || (self.scaling.minReplicas == 1 && self.scaling.maxReplicas == 1)",message="an Application with a ReadWriteOnce Volume runs exactly one replica"
// +kubebuilder:validation:XValidation:rule="self.kind != 'Worker' || !has(self.access)",message="a worker is not exposed, so it must not have access settings"
type ApplicationSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`
	// Kind is web (the default) or worker. It cannot be changed after creation.
	// +kubebuilder:default=Web
	Kind ApplicationKind `json:"kind,omitempty"`
	// Name identifies the Application within its Environment and, for kind=web,
	// is the base of the default hostname (ADR-0080, ADR-0130): a DNS-1035 label
	// of at most 40 characters. It cannot be changed after creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	Name string `json:"name"`
	// Access configures who may call the public endpoint (ADR-0122). Unset
	// means IAM. It is for kind=web only.
	Access *ApplicationAccess `json:"access,omitempty"`
	// AutoBuild configures Git-push triggered Builds (ADR-0084). Unset means off.
	AutoBuild *AutoBuildSpec `json:"autoBuild,omitempty"`
	Scaling   *ScalingPolicy `json:"scaling,omitempty"`
	Resources *ResourceSpec  `json:"resources,omitempty"`
	// ActiveReleaseRef names the Release to run. Empty means not deployed yet.
	// Promote and Rollback are both expressed as a rewrite of this field.
	ActiveReleaseRef string `json:"activeReleaseRef,omitempty"`
	// Suspended stops the Application: no Pod runs, but the Service,
	// ServiceAccount and pod template (which still follows activeReleaseRef) are
	// kept. Resuming redeploys activeReleaseRef in one step (ADR-0086).
	Suspended bool `json:"suspended,omitempty"`
	// Volumes are mounted into the container. An Application with a Volume is replaced with
	// Recreate and cannot be rolled out as a Canary (ADR-0176). A ReadWriteOnce Volume has one
	// holder, so an Application with one runs exactly one replica (ADR-0191).
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:XValidation:rule="self.all(a, self.exists_one(b, b.mountPath == a.mountPath))",message="each mountPath is used once"
	// +listType=map
	// +listMapKey=volumeRef
	Volumes []VolumeMount `json:"volumes,omitempty"`
}

// ApplicationStatus defines the observed state of Application.
type ApplicationStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	// CurrentReleaseRef is the Release the Orchestrator has actually applied;
	// it may briefly differ from spec.activeReleaseRef.
	CurrentReleaseRef string `json:"currentReleaseRef,omitempty"`
	ReadyReplicas     int32  `json:"readyReplicas,omitempty"`
	// ServiceAccountName is the Application's dedicated ServiceAccount, whose
	// projected token is the Pod's Workload Identity credential (ADR-0063).
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
	// Hostname is the full default hostname (ADR-0080): the paas.dev/hostname
	// label plus "." plus PLATFORM_APPS_BASE_DOMAIN. Empty until the
	// Orchestrator has claimed it, and while another Application holds it.
	Hostname string `json:"hostname,omitempty"`
	// Route is the backend the default-hostname IngressRoute targets. The
	// Orchestrator publishes it (canary and non-canary alike) so that
	// routing-controller can point custom-domain IngressRoutes at the same
	// backend. Nil for kind=worker, which is not routable.
	Route *WorkloadRoute `json:"route,omitempty"`
}

// WorkloadRoute is the Traefik backend a workload (Application or Function)
// publishes for custom-domain IngressRoutes: a plain Service, or a
// TraefikService while Flagger runs a canary.
type WorkloadRoute struct {
	// +kubebuilder:validation:Enum=Service;TraefikService
	Kind string `json:"kind"`
	// +kubebuilder:validation:MinLength=1
	Name string `json:"name"`
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`
	// Middlewares are same-Namespace Traefik Middleware names, in the order they
	// must apply. routing-controller lists them verbatim on the custom-domain
	// IngressRoute without interpreting them (ADR-0112).
	Middlewares []string `json:"middlewares,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Application is a deployable workload in one Environment Namespace.
type Application struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ApplicationSpec   `json:"spec,omitempty"`
	Status ApplicationStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ApplicationList contains a list of Application.
type ApplicationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Application `json:"items"`
}

func init() {
	register(&Application{}, &ApplicationList{})
}
