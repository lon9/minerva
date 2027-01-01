package function

import (
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	buildv1 "github.com/lon9/minerva/proto/paas/build/v1"
	functionv1 "github.com/lon9/minerva/proto/paas/function/v1"
)

// Settings are the mutable fields CreateFunction and UpdateFunction share. A
// zero value asks for the default: concurrency 1, 30 s timeout, at most 10
// instances, IAM invocation auth.
type Settings struct {
	DisplayName    string
	Concurrency    int32
	TimeoutSeconds int32
	Scaling        paasv1beta1.FunctionScaling
	Resources      *paasv1beta1.ResourceSpec
	InvocationAuth paasv1beta1.FunctionAuth
	Schedules      []paasv1beta1.FunctionSchedule
	Triggers       []paasv1beta1.FunctionTrigger
}

// CreateInput is the input of CreateFunction.
type CreateInput struct {
	ProjectID     string
	EnvironmentID string
	Name          string
	Settings      Settings
	// Labels may hold only the reserved paas.dev/managed-by label (ADR-0130).
	Labels map[string]string
}

// UpdateInput is the input of UpdateFunction (ADR-0130): the settings named in
// UpdateMask are taken from Resource; everything else, including the name and
// activeVersionRef, is kept.
type UpdateInput struct {
	ProjectID     string
	EnvironmentID string
	FunctionID    string
	// Resource carries the new values and, in Etag, the version the caller read.
	Resource   *functionv1.Function
	UpdateMask *fieldmaskpb.FieldMask
}

// CreateVersionInput is the input of CreateFunctionVersion.
type CreateVersionInput struct {
	// RequestID makes the create safe to retry (pkg/requestid).
	RequestID     string
	ProjectID     string
	EnvironmentID string
	FunctionID    string
	BuildID       string
	EntryPoint    string
	Container     paasv1beta1.FunctionContainerSpec
	ConfigRef     string
}

// DeployInput is the input of DeployFunction.
type DeployInput struct {
	ProjectID     string
	EnvironmentID string
	FunctionID    string
	Source        *buildv1.BuildSource
	EntryPoint    string
	Runtime       string
	Container     paasv1beta1.FunctionContainerSpec
	ConfigRef     string
	// RequestID makes the deploy safe to retry: a repeat returns the Build of the first call.
	RequestID string
}

// DeployResult is what DeployFunction returns at once: the Build it started and,
// when the rollout has already created one, the FunctionVersion.
type DeployResult struct {
	BuildID   string
	VersionID string
}
