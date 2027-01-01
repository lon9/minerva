package v1beta1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelGitCredentialID labels the objects of one GitCredential.
	LabelGitCredentialID = "paas.dev/git-credential-id"

	// Keys of the Secret a GitCredential's secretRef names (ADR-0084).
	// An HTTPSToken credential holds username and token; an SSHKey credential
	// holds the deploy key and the pinned host key line(s), because a first
	// connection never auto-accepts an unknown host.
	GitSecretKeyUsername   = "username"
	GitSecretKeyToken      = "token"
	GitSecretKeySSHKey     = "ssh-privatekey"
	GitSecretKeyKnownHosts = "known_hosts"

	// GitHubHost is the only host a GitHubApp credential is for (ADR-0121).
	GitHubHost = "github.com"
	// GitHubTokenUsername is the HTTPS username GitHub expects with an installation token.
	GitHubTokenUsername = "x-access-token"

	// LabelGitHubInstallationID and LabelGitHubRepositoryID label a GitHubApp
	// GitCredential so a push webhook finds it without scanning every credential.
	LabelGitHubInstallationID = "paas.dev/github-installation-id"
	LabelGitHubRepositoryID   = "paas.dev/github-repository-id"
)

// GitCredentialType is how a credential authenticates. A GitHubApp credential
// holds no secret: its token is minted from the GitHub App installation when a
// Build starts (ADR-0121).
// +kubebuilder:validation:Enum=HTTPSToken;SSHKey;GitHubApp
type GitCredentialType string

const (
	GitCredentialHTTPSToken GitCredentialType = "HTTPSToken"
	GitCredentialSSHKey     GitCredentialType = "SSHKey"
	GitCredentialGitHubApp  GitCredentialType = "GitHubApp"
)

// GitCredentialSpec holds the metadata of a Git credential. The secret values
// live in a K8s Secret in the same Namespace and never appear in the CRD, nor in
// a Build that refers to the credential by id (ADR-0084).
// +kubebuilder:validation:XValidation:rule="self.type == 'GitHubApp' ? (has(self.github) && !has(self.secretRef) && self.host == 'github.com') : (!has(self.github) && has(self.secretRef) && size(self.secretRef) > 0)",message="a GitHubApp credential has github and no secretRef; other types have a secretRef and no github"
type GitCredentialSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	DisplayName string            `json:"displayName"`
	Type        GitCredentialType `json:"type"`
	// Host is the only Git host the credential may be sent to: a lowercase DNS
	// name without scheme, user, port or path. A Build whose URL points elsewhere
	// is refused, so a credential cannot be pointed at a host the owner did not name.
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`
	Host string `json:"host"`
	// SecretRef names the Secret holding the values, in the same Namespace. Empty
	// for GitHubApp, which has no stored secret.
	// +optional
	SecretRef string `json:"secretRef,omitempty"`
	// GitHub is set for, and only for, a GitHubApp credential.
	// +optional
	GitHub *GitCredentialGitHub `json:"github,omitempty"`
}

// GitCredentialGitHub names the one repository of a GitHub App installation a
// GitHubApp credential may read.
type GitCredentialGitHub struct {
	// InstallationID is the GitHub installation, which must be linked to the
	// credential's Project through a GitHubInstallation.
	// +kubebuilder:validation:Minimum=1
	InstallationID int64 `json:"installationID"`
	// RepositoryID is GitHub's immutable id of the repository.
	// +kubebuilder:validation:Minimum=1
	RepositoryID int64 `json:"repositoryID"`
	// RepositoryFullName is "owner/name" at the time of selection, for display only.
	// +kubebuilder:validation:MaxLength=140
	RepositoryFullName string `json:"repositoryFullName"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced

// GitCredential is a Git credential an Environment's Builds may use.
type GitCredential struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec GitCredentialSpec `json:"spec,omitempty"`
}

// +kubebuilder:object:root=true

// GitCredentialList contains a list of GitCredential.
type GitCredentialList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GitCredential `json:"items"`
}

func init() {
	register(&GitCredential{}, &GitCredentialList{})
}
