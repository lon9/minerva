package application

import (
	"context"
	"errors"
	"fmt"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/clusterarch"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/services/build"
)

// ErrWebhookNotConfigured means this deployment has no webhook secret store, so
// Git-push Builds cannot be enabled (application-admin was started without it).
var ErrWebhookNotConfigured = errors.New("application: git webhooks are not configured")

// maxCredentialRefLength is the DNS-1123 label ceiling: the GitCredential is looked up by name.
const maxCredentialRefLength = 63

// WebhookSecrets stores each Application's webhook secret outside the tenant's
// Namespace. webhook.SecretStore implements it.
type WebhookSecrets interface {
	// Rotate generates a new secret, replacing any previous one, and returns it.
	Rotate(ctx context.Context, applicationID string) (string, error)
	// Delete removes the secret; a missing one is not an error.
	Delete(ctx context.Context, applicationID string) error
}

// WithWebhookSecrets enables RotateWebhookSecret and the secret cleanup on delete.
func WithWebhookSecrets(secrets WebhookSecrets) Option {
	return func(s *Service) { s.secrets = secrets }
}

// withResolvedAutoBuildURL fills an empty auto_build.url from a GitHub App
// credential (ADR-0121), which already selects the repository. The input is not
// modified; any other empty url is left for validateAutoBuild to refuse.
func (s *Service) withResolvedAutoBuildURL(ctx context.Context, environmentID string, a *paasv1beta1.AutoBuildSpec) (*paasv1beta1.AutoBuildSpec, error) {
	if a == nil || a.URL != "" {
		return a, nil
	}
	url, err := build.ResolveGitURL(ctx, s.client, environmentID, a.CredentialRef, a.URL)
	switch {
	case errors.Is(err, build.ErrGitCredentialNotFound):
		return nil, invalidArgument("auto_build.credential_ref names no GitCredential in the Environment")
	case errors.Is(err, build.ErrInvalidArgument):
		return nil, invalidArgument("auto_build.url is required unless credential_ref is a GitHub App credential")
	case err != nil:
		return nil, fmt.Errorf("application: resolve auto_build url: %w", err)
	}
	resolved := *a
	resolved.URL = url
	return &resolved, nil
}

// autoBuildForCluster fits the builder to the Environment's cluster (ADR-0144).
// Where Buildpacks is unsupported, an explicit "buildpacks" is refused and an
// empty builder is stored as buildkit, because the webhook reads empty as
// buildpacks. The input is not modified.
func (s *Service) autoBuildForCluster(ctx context.Context, projectID, environmentID string, a *paasv1beta1.AutoBuildSpec) (*paasv1beta1.AutoBuildSpec, error) {
	if a == nil || a.Builder == paasv1beta1.BuilderBuildKit {
		return a, nil
	}
	info, err := s.directory.GetEnvironment(ctx, projectID, environmentID)
	if err != nil {
		return nil, fmt.Errorf("application: read the environment's cluster architecture: %w", err)
	}
	if clusterarch.SupportsBuildpacks(info.ClusterArch) {
		return a, nil
	}
	if a.Builder == paasv1beta1.BuilderBuildpacks {
		return nil, invalidArgument("auto_build.builder buildpacks is not available on this environment's %s cluster; use buildkit", info.ClusterArch)
	}
	resolved := *a
	resolved.Builder = paasv1beta1.BuilderBuildKit
	return &resolved, nil
}

// validateAutoBuild applies the same rules a Build would: the URL and branch go
// through the clone step's check, so a setting that could never build is refused now.
func validateAutoBuild(a *paasv1beta1.AutoBuildSpec) error {
	if a == nil {
		return nil
	}
	if a.URL == "" {
		return invalidArgument("auto_build.url must not be empty")
	}
	if a.Branch == "" {
		return invalidArgument("auto_build.branch must not be empty")
	}
	if err := build.CheckGitSource(a.URL, a.Branch, a.ContextDir, a.DockerfilePath); err != nil {
		return invalidArgument("auto_build: %v", err)
	}
	switch a.Builder {
	case "", paasv1beta1.BuilderBuildpacks, paasv1beta1.BuilderBuildKit:
	default:
		return invalidArgument("auto_build.builder must be buildpacks or buildkit")
	}
	if a.DockerfilePath != "" && a.Builder != paasv1beta1.BuilderBuildKit {
		return invalidArgument("auto_build.dockerfile_path needs builder buildkit")
	}
	if ref := a.CredentialRef; ref != "" && (len(ref) > maxCredentialRefLength || !idfmt.DNS1123Label.MatchString(ref)) {
		return invalidArgument("auto_build.credential_ref is malformed")
	}
	return nil
}

// RotateWebhookSecret generates a new webhook secret for an Application the
// caller can see; the previous one stops verifying. The value is returned only here.
func (s *Service) RotateWebhookSecret(ctx context.Context, projectID, environmentID, applicationID string) (string, error) {
	if s.secrets == nil {
		return "", ErrWebhookNotConfigured
	}
	app, err := s.GetApplication(ctx, projectID, environmentID, applicationID)
	if err != nil {
		return "", err
	}
	secret, err := s.secrets.Rotate(ctx, app.Name)
	if err != nil {
		return "", fmt.Errorf("application: rotate webhook secret of %s: %w", applicationID, err)
	}
	return secret, nil
}
