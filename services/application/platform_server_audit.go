package application

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
)

// Audit names for a GitHub installation token issuance (DES-10, ADR-0048
// Decision 11). The token is a credential to a tenant's repositories, so every
// issuance and every refusal is recorded; the token itself never is.
const (
	auditActionGitHubTokenMint = "application.githubinstallations.mintToken"

	// The reason on a refused or failed issuance: a closed set, so nothing a
	// caller or GitHub sent can reach the trail.
	reasonCallerNotAllowed  = "caller_not_allowed"
	reasonClusterUnresolved = "cluster_unresolved"
	reasonNotFound          = "not_found"
	reasonUnavailable       = "installation_unavailable"
	reasonInvalidRequest    = "invalid_request"
	reasonGitHubOutage      = "github_unavailable"
	reasonInternal          = "internal"
)

// mintFailureOutcome says whether a failed issuance was a refusal (the request
// cannot be served as asked) or an error (the platform or GitHub failed).
func mintFailureOutcome(err error) auditlog.Outcome {
	switch {
	case errors.Is(err, ErrGitCredentialNotFound), errors.Is(err, ErrGitHubInstallationNotFound),
		errors.Is(err, ErrGitHubInstallationUnavailable), errors.Is(err, ErrGitHubNotConfigured),
		errors.Is(err, ErrInvalidArgument):
		return auditlog.OutcomeDenied
	default:
		return auditlog.OutcomeError
	}
}

func mintFailureReason(err error) string {
	switch {
	case errors.Is(err, ErrGitCredentialNotFound), errors.Is(err, ErrGitHubInstallationNotFound):
		return reasonNotFound
	case errors.Is(err, ErrGitHubInstallationUnavailable), errors.Is(err, ErrGitHubNotConfigured):
		return reasonUnavailable
	case errors.Is(err, ErrInvalidArgument):
		return reasonInvalidRequest
	case errors.Is(err, ErrGitHubTemporarilyUnavailable):
		return reasonGitHubOutage
	default:
		return reasonInternal
	}
}

// recordMint records one issuance attempt for the Project in msg, attributed to
// the calling trusted service. gc is nil when the credential was not reached.
func (s *PlatformServer) recordMint(ctx context.Context, c caller.Caller, msg *applicationv1.MintGitHubInstallationTokenRequest, gc *paasv1beta1.GitCredential, outcome auditlog.Outcome, reason string) {
	if s.audit == nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	var installationID, repositoryID int64
	if gc != nil && gc.Spec.GitHub != nil {
		installationID, repositoryID = gc.Spec.GitHub.InstallationID, gc.Spec.GitHub.RepositoryID
	}
	resourceID := ""
	if installationID != 0 {
		resourceID = strconv.FormatInt(installationID, 10)
	}
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    msg.GetProjectId(),
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       auditActionGitHubTokenMint,
		ResourceType: auditResourceGitHubInstallation,
		ResourceID:   resourceID,
		Outcome:      outcome,
		Metadata:     auditlog.MetadataWithClientID(mintEventMetadata(msg, repositoryID, reason), c.ClientID),
	})
}

func mintEventMetadata(msg *applicationv1.MintGitHubInstallationTokenRequest, repositoryID int64, reason string) string {
	b, err := json.Marshal(struct {
		EnvironmentID   string `json:"environment_id"`
		GitCredentialID string `json:"git_credential_id"`
		RepositoryID    int64  `json:"repository_id,omitempty"`
		Reason          string `json:"reason,omitempty"`
	}{
		EnvironmentID:   truncateUTF8(msg.GetEnvironmentId(), maxAuditFieldBytes),
		GitCredentialID: truncateUTF8(msg.GetGitCredentialId(), maxAuditFieldBytes),
		RepositoryID:    repositoryID,
		Reason:          reason,
	})
	if err != nil {
		return ""
	}
	return string(b)
}
