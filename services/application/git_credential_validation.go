package application

import (
	"regexp"
	"strings"
	"unicode"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/workloadid"
)

const (
	// MaxGitCredentialsPerEnvironment bounds the credentials (and their Secrets) one Environment holds.
	MaxGitCredentialsPerEnvironment = 50

	maxGitHostLength       = 253
	maxGitUsernameBytes    = 256
	maxGitTokenBytes       = 4096
	maxGitSSHKeyBytes      = 16 * 1024
	maxGitKnownHostsBytes  = 8 * 1024
	privateKeyPEMMarker    = "PRIVATE KEY-----"
	gitCredentialIDKindMsg = "git_credential_id is malformed"
)

// gitHostPattern mirrors GitCredentialSpec.Host's CRD pattern: a lowercase DNS
// name with no scheme, user, port or path.
var gitHostPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

func validateGitCredentialID(id string) error {
	if !workloadid.Valid(workloadid.GitCredential, id) {
		return invalidArgument(gitCredentialIDKindMsg)
	}
	return nil
}

// validateGitCredentialInput checks everything a credential is created from. The
// secret fields of the other type must be empty, so a value is never stored
// that no Build would read.
func validateGitCredentialInput(in GitCredentialCreateInput) error {
	if err := validateScope(in.ProjectID, in.EnvironmentID); err != nil {
		return err
	}
	if err := validateDisplayName(in.DisplayName); err != nil {
		return err
	}
	if in.Type == paasv1beta1.GitCredentialGitHubApp {
		return validateGitHubAppInput(in)
	}
	if in.GitHub != nil {
		return invalidArgument("github_repository is only for a github-app credential")
	}
	if in.Host == "" || len(in.Host) > maxGitHostLength || !gitHostPattern.MatchString(in.Host) {
		return invalidArgument("host must be a lowercase DNS name without scheme, user, port or path")
	}
	switch in.Type {
	case paasv1beta1.GitCredentialHTTPSToken:
		return validateHTTPSTokenSecret(in.Secret)
	case paasv1beta1.GitCredentialSSHKey:
		return validateSSHKeySecret(in.Secret)
	default:
		return invalidArgument("type must be https-token, ssh-key or github-app")
	}
}

// validateGitHubAppInput checks a github-app credential, which holds no secret
// and whose host is always github.com.
func validateGitHubAppInput(in GitCredentialCreateInput) error {
	if in.Host != "" && in.Host != paasv1beta1.GitHubHost {
		return invalidArgument("host must be %q or empty for a github-app credential", paasv1beta1.GitHubHost)
	}
	if in.Secret != (GitCredentialSecret{}) {
		return invalidArgument("secret must not be set for a github-app credential")
	}
	if in.GitHub == nil || in.GitHub.InstallationID <= 0 || in.GitHub.RepositoryID <= 0 {
		return invalidArgument("github_repository with installation_id and repository_id is required for a github-app credential")
	}
	return nil
}

func validateHTTPSTokenSecret(s GitCredentialSecret) error {
	if s.SSHPrivateKey != "" || s.KnownHosts != "" {
		return invalidArgument("ssh_private_key and known_hosts must not be set for an https-token credential")
	}
	if err := requireSingleLine("secret.username", s.Username, maxGitUsernameBytes); err != nil {
		return err
	}
	return requireSingleLine("secret.token", s.Token, maxGitTokenBytes)
}

func validateSSHKeySecret(s GitCredentialSecret) error {
	if s.Username != "" || s.Token != "" {
		return invalidArgument("username and token must not be set for an ssh-key credential")
	}
	if s.SSHPrivateKey == "" || len(s.SSHPrivateKey) > maxGitSSHKeyBytes || !strings.Contains(s.SSHPrivateKey, privateKeyPEMMarker) {
		return invalidArgument("secret.ssh_private_key must be a PEM or OpenSSH private key of at most %d bytes", maxGitSSHKeyBytes)
	}
	if strings.TrimSpace(s.KnownHosts) == "" || len(s.KnownHosts) > maxGitKnownHostsBytes {
		return invalidArgument("secret.known_hosts is required and at most %d bytes", maxGitKnownHostsBytes)
	}
	return nil
}

// requireSingleLine accepts a non-empty value without control characters: the
// username and token are handed to git's askpass helper line by line.
func requireSingleLine(field, value string, max int) error {
	if value == "" || len(value) > max {
		return invalidArgument("%s is required and at most %d bytes", field, max)
	}
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return invalidArgument("%s must not contain control characters", field)
	}
	return nil
}
