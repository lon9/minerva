package function

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/services/build"
)

// BuildTrigger starts Builds; *build.Service implements it.
type BuildTrigger interface {
	TriggerBuild(ctx context.Context, in build.TriggerInput) (*paasv1beta1.Build, error)
}

// WithBuildTrigger enables DeployFunction. Without it the operation answers
// UNIMPLEMENTED and names the manual path.
func WithBuildTrigger(b BuildTrigger) Option {
	return func(s *Service) { s.builds = b }
}

// Language runtimes the Functions Framework builder can build (spike S5).
var supportedRuntimes = []string{"nodejs", "python", "go"}

// Build env names the Google Cloud Buildpacks read to pick the function.
const (
	buildEnvFunctionTarget = "GOOGLE_FUNCTION_TARGET"
	buildEnvSignatureType  = "GOOGLE_FUNCTION_SIGNATURE_TYPE"
	buildEnvRuntime        = "GOOGLE_RUNTIME"
	signatureTypeHTTP      = "http"
)

// DeployIntent is what DeployFunction remembers on the Build (as the
// paas.dev/function-deploy annotation) so the Deployer can finish the rollout
// once the image exists.
type DeployIntent struct {
	FunctionID string                            `json:"functionId"`
	EntryPoint string                            `json:"entryPoint,omitempty"`
	ConfigRef  string                            `json:"configRef,omitempty"`
	Container  paasv1beta1.FunctionContainerSpec `json:"container"`
}

// ParseDeployIntent reads the intent from a Build's annotations. ok is false
// when the Build was not started by DeployFunction.
func ParseDeployIntent(annotations map[string]string) (intent DeployIntent, ok bool, err error) {
	raw := annotations[paasv1beta1.AnnotationBuildFunctionDeploy]
	if raw == "" {
		return DeployIntent{}, false, nil
	}
	if err := json.Unmarshal([]byte(raw), &intent); err != nil {
		return DeployIntent{}, false, fmt.Errorf("function: parse %s: %w", paasv1beta1.AnnotationBuildFunctionDeploy, err)
	}
	return intent, true, nil
}

// deployRequestScope keeps a deploy's request ids apart from those of TriggerBuild.
const deployRequestScope = "deploy-function"

// DeployFunction starts a standalone Build of the source and records the deploy
// intent on it; the Deployer creates and activates the FunctionVersion when the
// Build succeeds. It returns at once with the Build id, since the build takes
// minutes (ADR-0102: the caller follows the Function and its versions).
func (s *Service) DeployFunction(ctx context.Context, in DeployInput) (DeployResult, error) {
	if s.builds == nil {
		return DeployResult{}, fmt.Errorf("%w: DeployFunction is not available here; build the image with the Build service, then use CreateFunctionVersion and ActivateFunctionVersion", ErrNotImplemented)
	}
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return DeployResult{}, err
	}
	if err := validateFunctionID(in.FunctionID); err != nil {
		return DeployResult{}, err
	}
	if in.Source == nil {
		return DeployResult{}, invalidArgument("source is required")
	}
	src, err := build.SourceFromProto(in.Source)
	if err != nil {
		return DeployResult{}, errors.Join(ErrInvalidArgument, err)
	}
	if err := validateDeploy(src, in); err != nil {
		return DeployResult{}, err
	}
	if _, err := s.GetFunction(ctx, in.ProjectID, in.EnvironmentID, in.FunctionID); err != nil {
		return DeployResult{}, err
	}
	annotation, err := json.Marshal(DeployIntent{FunctionID: in.FunctionID, EntryPoint: in.EntryPoint, ConfigRef: in.ConfigRef, Container: in.Container})
	if err != nil {
		return DeployResult{}, fmt.Errorf("function: encode deploy intent: %w", err)
	}
	trigger := build.TriggerInput{
		ProjectID: in.ProjectID, EnvironmentID: in.EnvironmentID,
		DestinationRepository: in.FunctionID, Source: src,
		Annotations: map[string]string{paasv1beta1.AnnotationBuildFunctionDeploy: string(annotation)},
		RequestID:   in.RequestID, RequestScope: deployRequestScope,
	}
	if src.Type != paasv1beta1.BuildSourceImage {
		trigger.Builder = paasv1beta1.BuilderBuildpacks
		trigger.BuildpacksProfile = paasv1beta1.BuildpacksProfileFunction
		trigger.BuildEnv = []paasv1beta1.BuildEnvVar{
			{Name: buildEnvFunctionTarget, Value: in.EntryPoint},
			{Name: buildEnvSignatureType, Value: signatureTypeHTTP},
			{Name: buildEnvRuntime, Value: in.Runtime},
		}
	}
	b, err := s.builds.TriggerBuild(ctx, trigger)
	if err != nil {
		return DeployResult{}, mapBuildError(err)
	}
	return DeployResult{BuildID: b.Name}, nil
}

// validateDeploy checks the parts of a deploy the Build Service cannot: the
// runtime and entry point a source build needs, and the version settings.
func validateDeploy(src paasv1beta1.BuildSource, in DeployInput) error {
	if src.Type != paasv1beta1.BuildSourceImage {
		if in.EntryPoint == "" {
			return invalidArgument("entry_point is required for a source that is built")
		}
		if !slices.Contains(supportedRuntimes, in.Runtime) {
			return invalidArgument("runtime must be one of %v for a source that is built", supportedRuntimes)
		}
	}
	return validateVersionInput(in.EntryPoint, in.ConfigRef, in.Container)
}

// mapBuildError turns the Build Service's validation failures into the Function
// Service's own kinds; the retryable ones pass through unchanged.
func mapBuildError(err error) error {
	// A credential_ref that names no GitCredential is a bad argument of the deploy,
	// not a missing Function, so it is not reported as NOT_FOUND.
	if errors.Is(err, build.ErrInvalidArgument) || errors.Is(err, build.ErrGitCredentialNotFound) {
		return errors.Join(ErrInvalidArgument, err)
	}
	return fmt.Errorf("function: start build: %w", err)
}
