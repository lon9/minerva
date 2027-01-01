package build

import (
	"regexp"
	"time"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	maxRepositoryLength = 128
	// maxCredentialRefLength is the DNS-1123 label ceiling: a GitCredential id is an object name.
	maxCredentialRefLength = 63
)

// repositoryName is an OCI repository path: lowercase components joined by '/'.
var repositoryName = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)

// validateScope checks the identifiers every operation takes. They become a
// Namespace name and label values, so a malformed one is refused up front.
func validateScope(projectID, environmentID string) error {
	if projectID == "" {
		return invalidArgument("project_id must not be empty")
	}
	if !idfmt.IsEnvironmentID(environmentID) {
		return invalidArgument("environment_id is malformed")
	}
	return nil
}

func validateBuildID(id string) error {
	if !workloadid.Valid(workloadid.Build, id) {
		return invalidArgument("build_id is malformed")
	}
	return nil
}

func validateApplicationID(id string) error {
	if !workloadid.Valid(workloadid.Application, id) {
		return invalidArgument("application_id is malformed")
	}
	return nil
}

func validateRepository(repo string) error {
	if repo == "" {
		return invalidArgument("destination_repository must not be empty when no application_id is given")
	}
	if len(repo) > maxRepositoryLength || !repositoryName.MatchString(repo) {
		return invalidArgument("destination_repository must be lowercase path components of letters, digits, '.', '_' or '-'")
	}
	return nil
}

// validateSource checks the source variant matches its type and that a git URL
// can only be https or ssh (ADR-0084: no file://, http:// or git:// transports).
func validateSource(src paasv1beta1.BuildSource) error {
	switch src.Type {
	case paasv1beta1.BuildSourceGit:
		if src.Git == nil {
			return invalidArgument("source.git is required for a git source")
		}
		return validateGitSourceInput(src.Git)
	case paasv1beta1.BuildSourceTarball:
		if _, err := sourceSHA(src.TarballObjectRef); err != nil {
			return err
		}
	case paasv1beta1.BuildSourceImage:
		if src.ExistingImage == "" {
			return invalidArgument("source.existing_image is required for an image source")
		}
	case paasv1beta1.BuildSourceInline:
		return validateInlineSource(src.Inline)
	default:
		return invalidArgument("source must be one of git, tarball, existing_image or inline")
	}
	return nil
}

// validateGitSourceInput applies the clone step's own rules up front so the
// caller gets INVALID_ARGUMENT rather than a Build that fails later, and checks
// the credential id is an object name (it is looked up by name).
func validateGitSourceInput(git *paasv1beta1.GitSource) error {
	if _, err := checkGitSource(git); err != nil {
		return invalidArgument("source.git: %v", err)
	}
	if ref := git.CredentialRef; ref != "" && (len(ref) > maxCredentialRefLength || !idfmt.DNS1123Label.MatchString(ref)) {
		return invalidArgument("source.git.credential_ref is malformed")
	}
	return nil
}

// validateBuilder requires a builder for every source that actually builds, and
// none for an existing image, which skips the build.
func validateBuilder(src paasv1beta1.BuildSource, b paasv1beta1.Builder) error {
	if src.Type == paasv1beta1.BuildSourceImage {
		if b != "" {
			return invalidArgument("builder must not be set for an existing image source")
		}
		return nil
	}
	switch b {
	case paasv1beta1.BuilderBuildpacks, paasv1beta1.BuilderBuildKit:
		if err := checkDockerfileBuilder(src, b); err != nil {
			return invalidArgument("source.git: %v", err)
		}
		return nil
	case "":
		return invalidArgument("builder is required unless the source is an existing image")
	default:
		return invalidArgument("builder must be buildpacks or buildkit")
	}
}

func validateTimeout(seconds int32, max time.Duration) error {
	maxSeconds := int64(max / time.Second)
	if seconds < 0 || int64(seconds) > maxSeconds {
		return invalidArgument("timeout_seconds must be between 0 and %d", maxSeconds)
	}
	return nil
}

// CheckGitSource applies the clone step's own rules to a repository URL and a
// branch, context directory and Dockerfile path, so a caller that stores them for later Builds
// (Application.spec.autoBuild) refuses what a Build would refuse. It returns a
// plain error.
func CheckGitSource(repoURL, ref, contextDir, dockerfilePath string) error {
	_, err := checkGitSource(&paasv1beta1.GitSource{URL: repoURL, Ref: ref, ContextDir: contextDir, DockerfilePath: dockerfilePath})
	return err
}
