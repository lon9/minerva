package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelApplicationID labels a Build with the Application it was built for
	// (only set when spec.applicationRef is).
	LabelApplicationID = "paas.dev/application-id"

	// AnnotationBuildTrigger records what started a Build. Only a Build whose
	// trigger is BuildTriggerWebhook is released automatically (ADR-0084); a
	// manually triggered Build never is.
	AnnotationBuildTrigger = "paas.dev/trigger"
	// BuildTriggerWebhook marks a Build created by application-webhook.
	BuildTriggerWebhook = "webhook"

	// AnnotationBuildCancelRequested is set to "true" by CancelBuild. The spec is
	// immutable, so the request travels as metadata; build-controller deletes the
	// Pod and moves the Build to Cancelled.
	AnnotationBuildCancelRequested = "paas.dev/cancel-requested"

	// AnnotationBuildFunctionDeploy carries the deploy intent of a Build started by
	// DeployFunction (a JSON object). When the Build succeeds, the deployer turns it
	// into a FunctionVersion and activates it.
	AnnotationBuildFunctionDeploy = "paas.dev/function-deploy"
	// AnnotationBuildFunctionDeployed is set on such a Build as the last step of its
	// rollout; its value is the FunctionVersion that was created.
	AnnotationBuildFunctionDeployed = "paas.dev/function-deployed"
	// AnnotationBuildFunctionDeployFailed is set on such a Build once its failure
	// was reported to the Function's project, so the report is sent only once.
	AnnotationBuildFunctionDeployFailed = "paas.dev/function-deploy-failed"

	// ConditionBuildSucceeded is the Build condition build-controller sets when the
	// Build reaches a terminal phase; its reason says why it failed.
	ConditionBuildSucceeded = "Succeeded"

	// ConditionBuildQuotaExceeded is True while the Environment's ResourceQuota
	// rejects the Build Pod (ADR-0083). The Build stays Pending and is retried, so
	// this is not terminal; it turns False once the Pod is created.
	ConditionBuildQuotaExceeded = "QuotaExceeded"

	// ConditionBuildLogsArchived reports whether the Pod log was copied to the
	// system log bucket and status.logsRef set. False means the copy is being
	// retried; it never changes the Build's own outcome.
	ConditionBuildLogsArchived = "LogsArchived"

	// ConditionBuildAutoReleased reports the outcome of the automatic Release of a
	// webhook-triggered Build (ADR-0084). True means the Release exists (and was
	// activated if the Environment auto-activates); False carries the reason it is
	// being retried (NamespaceNotReady, RolloutInProgress, ReleaseFailed). It never
	// changes the Build's own outcome.
	ConditionBuildAutoReleased = "AutoReleased"
)

// BuildSourceType selects where a Build takes its input from.
// +kubebuilder:validation:Enum=Git;Tarball;Image;Inline
type BuildSourceType string

const (
	BuildSourceGit     BuildSourceType = "Git"
	BuildSourceTarball BuildSourceType = "Tarball"
	BuildSourceImage   BuildSourceType = "Image"
	BuildSourceInline  BuildSourceType = "Inline"
)

// Builder is the build tool run in the sandboxed Pod (ADR-0069/0070).
// +kubebuilder:validation:Enum=Buildpacks;BuildKit
type Builder string

const (
	BuilderBuildpacks Builder = "Buildpacks"
	BuilderBuildKit   Builder = "BuildKit"
)

// BuildPhase is the coarse lifecycle state of a Build.
// BuildpacksProfile selects which configured Buildpacks builder runs the build.
// Empty is the platform's general-purpose builder.
// +kubebuilder:validation:Enum=Function
type BuildpacksProfile string

const (
	// BuildpacksProfileFunction is the builder that implements the Functions
	// Framework contract (Google Cloud Buildpacks, FaaS ADR-0102).
	BuildpacksProfileFunction BuildpacksProfile = "Function"
)

// +kubebuilder:validation:Enum=Pending;Running;Succeeded;Failed;Cancelled
type BuildPhase string

const (
	BuildPhasePending   BuildPhase = "Pending"
	BuildPhaseRunning   BuildPhase = "Running"
	BuildPhaseSucceeded BuildPhase = "Succeeded"
	BuildPhaseFailed    BuildPhase = "Failed"
	// BuildPhaseCancelled is terminal: the user cancelled the Build before it
	// finished (AnnotationBuildCancelRequested). It is not a failure.
	BuildPhaseCancelled BuildPhase = "Cancelled"
)

// GitSource points at a git repository (ADR-0084).
type GitSource struct {
	// +kubebuilder:validation:MinLength=1
	URL string `json:"url"`
	// Ref is a branch, tag or commit; empty means the remote's default branch.
	Ref string `json:"ref,omitempty"`
	// CredentialRef optionally names a GitCredential (ADR-0084).
	CredentialRef string `json:"credentialRef,omitempty"`
	// ContextDir is the directory inside the repository that is built; empty
	// means the repository root. It is a relative path without "..", checked by
	// the services and again by the clone step.
	// +kubebuilder:validation:MaxLength=255
	ContextDir string `json:"contextDir,omitempty"`
	// DockerfilePath is the Dockerfile BuildKit builds, as a path from the
	// repository root (not from ContextDir); empty means <ContextDir>/Dockerfile.
	// Only the buildkit builder reads it.
	// +kubebuilder:validation:MaxLength=255
	DockerfilePath string `json:"dockerfilePath,omitempty"`
}

// InlineFile is one source file carried in the Build itself (ADR-0114).
type InlineFile struct {
	// Path is relative to the source root. The services reject "..", a leading
	// "/" and backslashes; the CRD only bounds the length.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	Path string `json:"path"`
	// Content is UTF-8 text, at most 64 KiB per file (the total is bounded by the
	// services).
	// +kubebuilder:validation:MaxLength=65536
	Content string `json:"content"`
}

// InlineSource is a small source tree stored in the Build (ADR-0114).
type InlineSource struct {
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Files []InlineFile `json:"files"`
}

// BuildSource is the input of a Build. Exactly the field matching Type is set.
// +kubebuilder:validation:XValidation:rule="self.type != 'Git' || has(self.git)",message="source.git is required when source.type is Git"
// +kubebuilder:validation:XValidation:rule="self.type != 'Tarball' || (has(self.tarballObjectRef) && size(self.tarballObjectRef) > 0)",message="source.tarballObjectRef is required when source.type is Tarball"
// +kubebuilder:validation:XValidation:rule="self.type != 'Image' || (has(self.existingImage) && size(self.existingImage) > 0)",message="source.existingImage is required when source.type is Image"
// +kubebuilder:validation:XValidation:rule="self.type != 'Inline' || has(self.inline)",message="source.inline is required when source.type is Inline"
type BuildSource struct {
	Type BuildSourceType `json:"type"`
	Git  *GitSource      `json:"git,omitempty"`
	// Inline is set only for type inline.
	Inline *InlineSource `json:"inline,omitempty"`
	// TarballObjectRef is the reference CreateSourceUpload issued, "<upload id>.<sha256>"; the
	// object is under the Build's own Project (ADR-0164).
	TarballObjectRef string `json:"tarballObjectRef,omitempty"`
	// ExistingImage skips the build; it is resolved to a digest at Build time (ADR-0088).
	ExistingImage string `json:"existingImage,omitempty"`
}

// BuildDestination is where the built image is pushed.
type BuildDestination struct {
	// Repository is the repository name inside the project's registry namespace;
	// the server prepends "<project_id>/".
	// +kubebuilder:validation:MinLength=1
	Repository string `json:"repository"`
}

// BuildEnvVar is a literal, non-secret variable set for the build itself (not
// the image), e.g. a Functions Framework target or language runtime. The name
// is restricted so it is safe as a file name and an env var suffix.
type BuildEnvVar struct {
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[A-Z][A-Z0-9_]*$`
	Name string `json:"name"`
	// +kubebuilder:validation:MaxLength=1024
	Value string `json:"value,omitempty"`
}

// BuildSpec defines the desired state of Build. It is immutable after creation.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="spec is immutable"
// +kubebuilder:validation:XValidation:rule="self.source.type == 'Image' || has(self.builder)",message="builder is required unless source.type is Image"
// +kubebuilder:validation:XValidation:rule="!has(self.buildpacksProfile) || (has(self.builder) && self.builder == 'Buildpacks')",message="buildpacksProfile requires builder Buildpacks"
type BuildSpec struct {
	// ApplicationRef optionally names the Application the image is built for (ADR-0073).
	ApplicationRef string           `json:"applicationRef,omitempty"`
	Destination    BuildDestination `json:"destination"`
	Source         BuildSource      `json:"source"`
	Builder        Builder          `json:"builder,omitempty"`
	// BuildpacksProfile picks a non-default Buildpacks builder; only meaningful
	// with builder buildpacks.
	BuildpacksProfile BuildpacksProfile `json:"buildpacksProfile,omitempty"`
	// BuildEnv is passed to the builder as platform env files, so only the
	// buildpacks builder honours it.
	// +kubebuilder:validation:MaxItems=32
	BuildEnv []BuildEnvVar `json:"buildEnv,omitempty"`
	// TimeoutSeconds bounds the build Pod (activeDeadlineSeconds, ADR-0083); zero means the platform default.
	// +kubebuilder:validation:Minimum=0
	TimeoutSeconds int32 `json:"timeoutSeconds,omitempty"`
}

// BuildStatus is the observed state of a Build, written by build-controller.
type BuildStatus struct {
	Phase BuildPhase `json:"phase,omitempty"`
	// ImageRef is the pushed image by digest, set on success.
	ImageRef string `json:"imageRef,omitempty"`
	// ResolvedCommit is the commit SHA a git ref resolved to (ADR-0084).
	ResolvedCommit string `json:"resolvedCommit,omitempty"`
	// LogsRef points at the archived build log.
	LogsRef        string             `json:"logsRef,omitempty"`
	StartTime      *metav1.Time       `json:"startTime,omitempty"`
	CompletionTime *metav1.Time       `json:"completionTime,omitempty"`
	Conditions     []metav1.Condition `json:"conditions,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Namespaced

// Build produces a container image from a source, or records an existing one.
type Build struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   BuildSpec   `json:"spec,omitempty"`
	Status BuildStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// BuildList contains a list of Build.
type BuildList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Build `json:"items"`
}

func init() {
	register(&Build{}, &BuildList{})
}
