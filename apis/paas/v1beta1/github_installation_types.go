package v1beta1

import (
	"strconv"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GitHubInstallationName is the object name for an installation. Using the
// installation id as the name is what makes "one installation, one Project"
// hold: a second link attempt fails with AlreadyExists (ADR-0121 Decision 3).
func GitHubInstallationName(installationID int64) string {
	return "ghi-" + strconv.FormatInt(installationID, 10)
}

// GitHubInstallationState mirrors what GitHub last told us about an installation.
// It is a correction for display and early rejection, never the basis of access:
// every token is minted against GitHub, which has the final say.
// +kubebuilder:validation:Enum=Active;Suspended;Deleted
type GitHubInstallationState string

const (
	GitHubInstallationActive    GitHubInstallationState = "Active"
	GitHubInstallationSuspended GitHubInstallationState = "Suspended"
	GitHubInstallationDeleted   GitHubInstallationState = "Deleted"
)

// GitHubInstallationSpec links one GitHub App installation to one Project. It
// holds no secret.
type GitHubInstallationSpec struct {
	// +kubebuilder:validation:Minimum=1
	InstallationID int64 `json:"installationID"`
	// +kubebuilder:validation:MinLength=1
	ProjectID string `json:"projectID"`
	// AccountLogin and AccountType describe the GitHub account the App is installed on.
	// +kubebuilder:validation:MinLength=1
	AccountLogin string `json:"accountLogin"`
	// +kubebuilder:validation:Enum=User;Organization
	AccountType string `json:"accountType"`
	// RepositorySelection is "all" or "selected", as GitHub reports it.
	// +kubebuilder:validation:Enum=all;selected
	RepositorySelection string `json:"repositorySelection"`
	// CreatedBy is the principal who linked the installation.
	// +kubebuilder:validation:MinLength=1
	CreatedBy string `json:"createdBy"`
}

// GitHubInstallationStatus is the mirrored state.
type GitHubInstallationStatus struct {
	// +optional
	State GitHubInstallationState `json:"state,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:resource:scope=Namespaced

// GitHubInstallation links a GitHub App installation to a Project. It lives in
// Application Service's own Namespace, outside every tenant Namespace.
type GitHubInstallation struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GitHubInstallationSpec   `json:"spec,omitempty"`
	Status GitHubInstallationStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// GitHubInstallationList contains a list of GitHubInstallation.
type GitHubInstallationList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GitHubInstallation `json:"items"`
}

func init() {
	register(&GitHubInstallation{}, &GitHubInstallationList{})
}
