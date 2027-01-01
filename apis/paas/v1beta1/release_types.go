package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelReleaseID labels a Release with its own id so it can be listed cheaply.
	LabelReleaseID = "paas.dev/release-id"

	// ConditionReleaseReady is the Release condition the Orchestrator sets from
	// the rollout's outcome; its reason says why a Release failed.
	ConditionReleaseReady = "Ready"
)

// ProbeType selects how a probe checks the container.
// +kubebuilder:validation:Enum=HTTP;TCP;Exec
type ProbeType string

const (
	ProbeHTTP ProbeType = "HTTP"
	ProbeTCP  ProbeType = "TCP"
	ProbeExec ProbeType = "Exec"
)

// ProbeSpec is a readiness or liveness check (ADR-0078).
// +kubebuilder:validation:XValidation:rule="self.type != 'HTTP' || (has(self.path) && size(self.path) > 0)",message="path is required when type is HTTP"
// +kubebuilder:validation:XValidation:rule="self.type != 'Exec' || (has(self.command) && size(self.command) > 0)",message="command is required when type is Exec"
type ProbeSpec struct {
	Type ProbeType `json:"type"`
	// Path is the HTTP path probed on the container port (type=http).
	Path string `json:"path,omitempty"`
	// Command is run in the container (type=exec).
	Command []string `json:"command,omitempty"`
	// +kubebuilder:validation:Minimum=0
	InitialDelaySeconds int32 `json:"initialDelaySeconds,omitempty"`
	// +kubebuilder:validation:Minimum=0
	PeriodSeconds int32 `json:"periodSeconds,omitempty"`
	// +kubebuilder:validation:Minimum=0
	FailureThreshold int32 `json:"failureThreshold,omitempty"`
}

// EnvVar is a literal, non-secret environment variable. Secrets go through
// ConfigRevision (ADR-0078), never here.
type EnvVar struct {
	// +kubebuilder:validation:MinLength=1
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// ContainerSpec is how the Release's container is started; it lives in the
// Release so a Rollback brings it back along with the image (ADR-0078).
type ContainerSpec struct {
	// Port is the container port traffic is routed to. It is required for a web
	// Application. A worker receives no traffic (ADR-0085) and may leave it unset,
	// or declare one cluster-internal TCP port (ADR-0177) that gets a ClusterIP
	// Service only. CreateRelease enforces that because it depends on the kind.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port           int32      `json:"port,omitempty"`
	Command        []string   `json:"command,omitempty"`
	Args           []string   `json:"args,omitempty"`
	Env            []EnvVar   `json:"env,omitempty"`
	ReadinessProbe *ProbeSpec `json:"readinessProbe,omitempty"`
	LivenessProbe  *ProbeSpec `json:"livenessProbe,omitempty"`
}

// RolloutType is how a new Release replaces the running one. BlueGreen is
// deliberately absent: Flagger's Traefik provider cannot analyse it (spike 5).
// +kubebuilder:validation:Enum=RollingUpdate;Canary
type RolloutType string

const (
	RolloutRollingUpdate RolloutType = "RollingUpdate"
	RolloutCanary        RolloutType = "Canary"
)

// CanaryStep is one traffic-weight step of a canary rollout.
type CanaryStep struct {
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	Weight int32 `json:"weight"`
}

// RolloutAnalysis selects a platform-defined MetricTemplate profile; tenants
// never supply PromQL (ADR-0071).
type RolloutAnalysis struct {
	Enabled bool   `json:"enabled"`
	Profile string `json:"profile,omitempty"`
}

// RolloutStrategy is the Release's rollout policy.
// +kubebuilder:validation:XValidation:rule="self.type != 'Canary' || (has(self.canarySteps) && size(self.canarySteps) > 0)",message="canarySteps is required when type is Canary"
// +kubebuilder:validation:XValidation:rule="self.type == 'Canary' || !has(self.canarySteps)",message="canarySteps is only allowed when type is Canary"
type RolloutStrategy struct {
	Type RolloutType `json:"type"`
	// +kubebuilder:validation:MaxItems=20
	CanarySteps []CanaryStep     `json:"canarySteps,omitempty"`
	Analysis    *RolloutAnalysis `json:"analysis,omitempty"`
}

// ReleaseSpec defines one deployable version of an Application. It is immutable
// after creation.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type ReleaseSpec struct {
	// +kubebuilder:validation:MinLength=1
	ApplicationRef string `json:"applicationRef"`
	// +kubebuilder:validation:MinLength=1
	BuildRef string `json:"buildRef"`
	// ConfigRef optionally names a ConfigRevision in the same Namespace (ADR-0078).
	ConfigRef       string          `json:"configRef,omitempty"`
	Container       ContainerSpec   `json:"container"`
	RolloutStrategy RolloutStrategy `json:"rolloutStrategy"`
}

// ReleasePhase is the coarse lifecycle state of a Release, mapped by the
// Orchestrator from the rollout's state (ADR-0071).
// +kubebuilder:validation:Enum=Pending;RollingOut;Active;Superseded;Failed
type ReleasePhase string

const (
	ReleasePhasePending    ReleasePhase = "Pending"
	ReleasePhaseRollingOut ReleasePhase = "RollingOut"
	ReleasePhaseActive     ReleasePhase = "Active"
	ReleasePhaseSuperseded ReleasePhase = "Superseded"
	ReleasePhaseFailed     ReleasePhase = "Failed"
)

// ReleaseStatus is the observed state of a Release, written by the Orchestrator.
type ReleaseStatus struct {
	Phase ReleasePhase `json:"phase,omitempty"`
	// TrafficPercentage is the share of traffic on this Release (0-100).
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=100
	TrafficPercentage int32              `json:"trafficPercentage,omitempty"`
	Conditions        []metav1.Condition `json:"conditions,omitempty"`
	// RolloutStartedAt is when the canary rollout of this Release started. A
	// result the canary reached before it belongs to another Release. A resume
	// keeps it.
	RolloutStartedAt *metav1.Time `json:"rolloutStartedAt,omitempty"`
	// ProgressingSince is when the Release last entered RollingOut; a canary
	// that has not moved since is eventually given up on.
	ProgressingSince *metav1.Time `json:"progressingSince,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Release pins an Application to a Build's image plus how to run and roll it out.
type Release struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ReleaseSpec   `json:"spec,omitempty"`
	Status ReleaseStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// ReleaseList contains a list of Release.
type ReleaseList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Release `json:"items"`
}

func init() {
	register(&Release{}, &ReleaseList{})
}
