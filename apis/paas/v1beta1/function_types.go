package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelFunctionID labels a Function with its own id (and the objects the
	// FunctionReconciler derives from it) so they can be listed cheaply.
	LabelFunctionID = "paas.dev/function-id"
	// LabelFunctionSchedule carries the schedule name on the CronJob built for
	// it; the CronJob's own name is a hash because the name would not fit.
	LabelFunctionSchedule = "paas.dev/function-schedule"

	// WorkloadKindFunction is the LabelWorkloadKind value of a Function's Pods
	// (ADR-0079); WorkloadKindFunctionSchedule is that of its scheduled invoker Jobs.
	WorkloadKindFunction         = "function"
	WorkloadKindFunctionSchedule = "function-schedule"

	// ConditionFunctionReady and ConditionFunctionDegraded are the only Function
	// condition types; the reason of a False Ready / True Degraded says why
	// (VersionNotReady, BuildMissing, QuotaExceeded, NonRootRequired,
	// HostnameConflict, KnativeUnavailable).
	ConditionFunctionReady    = "Ready"
	ConditionFunctionDegraded = "Degraded"
)

// FunctionAuth is how a Function's public endpoint authenticates callers (ADR-0111).
// +kubebuilder:validation:Enum=IAM;Public
type FunctionAuth string

const (
	// FunctionAuthIAM requires a Bearer token holding function.functions.invoke.
	FunctionAuthIAM FunctionAuth = "IAM"
	// FunctionAuthPublic is unauthenticated and must be chosen explicitly.
	FunctionAuthPublic FunctionAuth = "Public"
)

// The defaulted fields are omitempty so a zero value sent by a Go client is
// omitted and the CRD default applies, as in JobSpec.

// FunctionScaling bounds the instance count. Zero minInstances is scale-to-zero.
// +kubebuilder:validation:XValidation:rule="self.minInstances <= self.maxInstances",message="minInstances must not exceed maxInstances"
type FunctionScaling struct {
	// +kubebuilder:default=0
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=10
	MinInstances int32 `json:"minInstances,omitempty"`
	// +kubebuilder:default=10
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	MaxInstances int32 `json:"maxInstances,omitempty"`
}

// FunctionInvocation configures who may call the public endpoint (ADR-0111).
type FunctionInvocation struct {
	// +kubebuilder:default=IAM
	Auth FunctionAuth `json:"auth,omitempty"`
}

// FunctionSchedule is one cron-driven HTTP call to the Function (ADR-0110).
type FunctionSchedule struct {
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`
	Name string `json:"name"`
	// Cron is a five-field expression evaluated in UTC, so the shortest
	// interval is one minute.
	// +kubebuilder:validation:Pattern=`^[0-9*/,A-Za-z?-]+( [0-9*/,A-Za-z?-]+){4}$`
	Cron string `json:"cron"`
	// +kubebuilder:validation:Enum=GET;POST;PUT;PATCH;DELETE
	Method string `json:"method"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:Pattern=`^/.*$`
	Path string `json:"path"`
	// +kubebuilder:validation:MaxProperties=16
	Headers map[string]string `json:"headers,omitempty"`
	// +kubebuilder:validation:MaxLength=4096
	Body string `json:"body,omitempty"`
}

// FunctionTriggerType names the event source of a FunctionTrigger.
// +kubebuilder:validation:Enum=PubSub
type FunctionTriggerType string

const FunctionTriggerTypePubSub FunctionTriggerType = "PubSub"

// FunctionTrigger delivers the messages of one PubSub Subscription to the
// Function as CloudEvents over HTTP (ADR-0110). The Subscription must already
// exist in the Function's Project; the dispatcher only consumes it.
type FunctionTrigger struct {
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$`
	Name string              `json:"name"`
	Type FunctionTriggerType `json:"type"`
	// Topic and Subscription use the PubSub naming rules: 1-63 lowercase
	// letters, digits or hyphens, starting with a letter.
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	Topic string `json:"topic"`
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]{0,61}[a-z0-9])?$`
	Subscription string `json:"subscription"`
	// BatchSize is the messages pulled per request; each is delivered as its
	// own HTTP call.
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	BatchSize int32 `json:"batchSize,omitempty"`
	// Path is the request path the events are delivered to.
	// +kubebuilder:default="/"
	// +kubebuilder:validation:MaxLength=1024
	// +kubebuilder:validation:Pattern=`^/.*$`
	Path string `json:"path,omitempty"`
}

// FunctionSpec defines a Function: the mutable, version-independent part of a
// FaaS workload. What runs lives in the immutable FunctionVersion that
// ActiveVersionRef points at (ADR-0109).
type FunctionSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string `json:"displayName"`
	// Name identifies the Function within its Environment (ADR-0130) and is the
	// DNS-1035 label the hostname is built from; unique across Applications and
	// Functions, and fixed at creation.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=40
	// +kubebuilder:validation:Pattern=`^[a-z]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="name is immutable"
	Name string `json:"name"`
	// ActiveVersionRef names the FunctionVersion to run; empty means not
	// deployed yet. Deploy and Rollback are both a rewrite of this field.
	ActiveVersionRef string `json:"activeVersionRef,omitempty"`
	// Concurrency is the requests one instance handles at a time.
	// +kubebuilder:default=1
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	Concurrency int32 `json:"concurrency,omitempty"`
	// TimeoutSeconds bounds one request, at most five minutes.
	// +kubebuilder:default=30
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=300
	TimeoutSeconds int32           `json:"timeoutSeconds,omitempty"`
	Scaling        FunctionScaling `json:"scaling"`
	Resources      *ResourceSpec   `json:"resources,omitempty"`
	// +kubebuilder:default={auth: IAM}
	Invocation FunctionInvocation `json:"invocation"`
	// +kubebuilder:validation:MaxItems=10
	// +listType=map
	// +listMapKey=name
	Schedules []FunctionSchedule `json:"schedules,omitempty"`
	// +kubebuilder:validation:MaxItems=10
	// +listType=map
	// +listMapKey=name
	Triggers []FunctionTrigger `json:"triggers,omitempty"`
}

// FunctionTriggerState is what the dispatcher last observed about one trigger.
// +kubebuilder:validation:Enum=Running;SubscriptionNotFound;Error
type FunctionTriggerState string

const (
	// FunctionTriggerRunning: the Subscription resolved and its Consumer is being pulled.
	FunctionTriggerRunning FunctionTriggerState = "Running"
	// FunctionTriggerSubscriptionNotFound: no ACTIVE Topic/Subscription of that
	// name exists in the Project (never created, or deleted). The dispatcher
	// keeps retrying, so creating it makes the trigger start.
	FunctionTriggerSubscriptionNotFound FunctionTriggerState = "SubscriptionNotFound"
	// FunctionTriggerError: the dispatcher failed to serve the trigger for
	// another reason (PubSub Service or NATS unreachable, say) and is retrying.
	FunctionTriggerError FunctionTriggerState = "Error"
)

// FunctionTriggerStatus is the dispatcher's view of one spec.triggers[] entry.
// Entries whose name is no longer in spec.triggers are stale and ignored.
type FunctionTriggerStatus struct {
	// Name is the spec.triggers[].name this status belongs to.
	Name  string               `json:"name"`
	State FunctionTriggerState `json:"state"`
	// Message is a short, non-sensitive reason for a state other than Running.
	Message string `json:"message,omitempty"`
	// LastTransitionTime is when State last changed.
	LastTransitionTime metav1.Time `json:"lastTransitionTime"`
	// LastDroppedTime is when a message last ran out of deliveries (the
	// Subscription's max_deliver) and was dropped without the Function
	// accepting it.
	LastDroppedTime *metav1.Time `json:"lastDroppedTime,omitempty"`
}

// FunctionStatus is the observed state of a Function, written by the Orchestrator
// (everything except Triggers, which the trigger dispatcher writes).
type FunctionStatus struct {
	ObservedGeneration int64              `json:"observedGeneration,omitempty"`
	Conditions         []metav1.Condition `json:"conditions,omitempty"`
	// CurrentVersionRef is the FunctionVersion actually receiving traffic; it
	// trails ActiveVersionRef until the new Revision is Ready.
	CurrentVersionRef string `json:"currentVersionRef,omitempty"`
	// Hostname is <name>-<hash>.<apps-domain>, recorded at creation and never changed.
	Hostname           string `json:"hostname,omitempty"`
	ServiceAccountName string `json:"serviceAccountName,omitempty"`
	// Route is the backend and middleware chain of the public IngressRoute,
	// published so routing-controller can serve custom domains through the same
	// auth and limits. Nil whenever the Function is not publicly routable
	// (ADR-0112).
	Route *WorkloadRoute `json:"route,omitempty"`
	// Triggers is written by function-trigger-dispatcher, one entry per trigger
	// it has reported on.
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=10
	Triggers []FunctionTriggerStatus `json:"triggers,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Function is a scale-to-zero HTTP workload in one Environment Namespace.
type Function struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunctionSpec   `json:"spec,omitempty"`
	Status FunctionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// FunctionList contains a list of Function.
type FunctionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Function `json:"items"`
}

// FunctionVersionPhase is the coarse lifecycle state of a FunctionVersion,
// mapped by the Orchestrator from the Knative Configuration.
// +kubebuilder:validation:Enum=Pending;Ready;Failed;Superseded
type FunctionVersionPhase string

const (
	FunctionVersionPending    FunctionVersionPhase = "Pending"
	FunctionVersionReady      FunctionVersionPhase = "Ready"
	FunctionVersionFailed     FunctionVersionPhase = "Failed"
	FunctionVersionSuperseded FunctionVersionPhase = "Superseded"
)

// FunctionContainerSpec is how the Version's container is started: a Release's
// container without port and probes (Knative sets PORT and probes the socket).
type FunctionContainerSpec struct {
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=4096
	Command []string `json:"command,omitempty"`
	// +kubebuilder:validation:MaxItems=64
	// +kubebuilder:validation:items:MaxLength=4096
	Args []string `json:"args,omitempty"`
	// Env holds literal, non-secret variables; secrets go through configRef.
	Env []EnvVar `json:"env,omitempty"`
}

// FunctionVersionSpec is immutable after creation (ADR-0109).
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
type FunctionVersionSpec struct {
	// +kubebuilder:validation:MinLength=1
	FunctionRef string `json:"functionRef"`
	// BuildRef names the Build whose image runs; any source type is accepted.
	// +kubebuilder:validation:MinLength=1
	BuildRef string `json:"buildRef"`
	// EntryPoint is the Functions Framework function name; empty for a custom image.
	EntryPoint string                `json:"entryPoint,omitempty"`
	Container  FunctionContainerSpec `json:"container,omitempty"`
	// ConfigRef optionally names a ConfigRevision in the same Namespace (ADR-0078).
	ConfigRef string `json:"configRef,omitempty"`
}

// FunctionVersionStatus is the observed state of a FunctionVersion.
type FunctionVersionStatus struct {
	Phase      FunctionVersionPhase `json:"phase,omitempty"`
	Conditions []metav1.Condition   `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// FunctionVersion is one immutable deployable snapshot of a Function.
type FunctionVersion struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FunctionVersionSpec   `json:"spec,omitempty"`
	Status FunctionVersionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// FunctionVersionList contains a list of FunctionVersion.
type FunctionVersionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FunctionVersion `json:"items"`
}

func init() {
	register(&Function{}, &FunctionList{}, &FunctionVersion{}, &FunctionVersionList{})
}
