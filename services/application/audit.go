package application

import (
	"context"
	"encoding/json"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionApplicationCreate = "application.applications.create"
	auditActionApplicationUpdate = "application.applications.update"
	auditActionApplicationDelete = "application.applications.delete"
	// Suspend and resume are separate actions so the usage-metering source
	// (ADR-0086) can tell the stopped periods apart.
	auditActionApplicationSuspend = "application.applications.suspend"
	auditActionApplicationResume  = "application.applications.resume"
	// The secret itself is never part of the event.
	auditActionApplicationRotateWebhookSecret = "application.applications.rotateWebhookSecret"

	auditResourceApplication = "application"

	auditActionEnvironmentSetAutoActivate = "application.environments.setAutoActivate"
	auditResourceEnvironment              = "environment"

	auditActionJobCreate = "application.jobs.create"
	auditActionJobUpdate = "application.jobs.update"
	auditActionJobDelete = "application.jobs.delete"
	auditActionJobRun    = "application.jobs.run"

	auditResourceJob = "job"

	auditActionVolumeCreate = "application.volumes.create"
	auditActionVolumeUpdate = "application.volumes.update"
	auditActionVolumeDelete = "application.volumes.delete"

	auditResourceVolume = "volume"

	auditActionGitCredentialCreate = "application.gitcredentials.create"
	auditActionGitCredentialDelete = "application.gitcredentials.delete"

	auditResourceGitCredential = "gitcredential"

	// Linking and unlinking a GitHub App installation change which repositories a Project's
	// Builds may read (ADR-0121). The resource id is the installation id.
	auditActionGitHubInstallationLink   = "application.githubinstallations.link"
	auditActionGitHubInstallationUnlink = "application.githubinstallations.unlink"

	auditResourceGitHubInstallation = "githubinstallation"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event whose metadata exceeds 16 KiB and never
// resends it, so an unbounded display name would silently lose its event.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful create, update and
// delete operations. Without it, or with a nil recorder, nothing is recorded.
// Recording never changes an RPC's result: auditlog.Recorder.Record neither
// blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation on an Application, attributed
// to the caller in req's ForwardAuth headers and scoped to projectID. A request
// with no identifiable caller is not recorded: it was rejected before reaching
// the operation, and an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, projectID, action, applicationID, metadata string) {
	s.recordResourceEvent(ctx, projectID, action, auditResourceApplication, applicationID, metadata)
}

// recordResourceEvent is recordEvent for any resource type this service owns.
func (s *Server) recordResourceEvent(ctx context.Context, projectID, action, resourceType, resourceID, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

func applicationEventMetadata(environmentID, displayName string) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		DisplayName   string `json:"display_name,omitempty"`
	}{EnvironmentID: truncateUTF8(environmentID, maxAuditFieldBytes), DisplayName: truncateUTF8(displayName, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// applicationAccessEventMetadata is applicationEventMetadata plus the endpoint's
// auth mode, so a switch between IAM and PUBLIC is visible in the audit trail
// (ADR-0122). A worker has no endpoint and records none.
func applicationAccessEventMetadata(environmentID string, app *paasv1beta1.Application) string {
	var accessAuth string
	if app.Spec.Kind != paasv1beta1.ApplicationKindWorker {
		accessAuth = string(effectiveAccessAuth(app))
	}
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		DisplayName   string `json:"display_name,omitempty"`
		AccessAuth    string `json:"access_auth,omitempty"`
	}{EnvironmentID: truncateUTF8(environmentID, maxAuditFieldBytes), DisplayName: truncateUTF8(app.Spec.DisplayName, maxAuditFieldBytes), AccessAuth: accessAuth})
	if err != nil {
		return ""
	}
	return string(b)
}

// effectiveAccessAuth is the mode in force: unset means IAM.
func effectiveAccessAuth(app *paasv1beta1.Application) paasv1beta1.ApplicationAuth {
	if app.Spec.Access != nil && app.Spec.Access.Auth == paasv1beta1.ApplicationAuthPublic {
		return paasv1beta1.ApplicationAuthPublic
	}
	return paasv1beta1.ApplicationAuthIAM
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}

// jobEventMetadata is applicationEventMetadata for a Job; runName is set only
// for a manual run.
func jobEventMetadata(environmentID, displayName, runName string) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		DisplayName   string `json:"display_name,omitempty"`
		RunName       string `json:"run_name,omitempty"`
	}{EnvironmentID: truncateUTF8(environmentID, maxAuditFieldBytes), DisplayName: truncateUTF8(displayName, maxAuditFieldBytes), RunName: truncateUTF8(runName, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

func autoActivateEventMetadata(enabled bool) string {
	b, err := json.Marshal(struct {
		AutoActivate bool `json:"auto_activate"`
	}{AutoActivate: enabled})
	if err != nil {
		return ""
	}
	return string(b)
}

// gitCredentialEventMetadata names where the credential lives and which host it
// is for. The secret values are never part of an event.
func gitCredentialEventMetadata(environmentID, displayName, host string) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		DisplayName   string `json:"display_name,omitempty"`
		Host          string `json:"host,omitempty"`
	}{EnvironmentID: truncateUTF8(environmentID, maxAuditFieldBytes), DisplayName: truncateUTF8(displayName, maxAuditFieldBytes), Host: truncateUTF8(host, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// githubInstallationEventMetadata names the GitHub account of an installation.
func githubInstallationEventMetadata(accountLogin string) string {
	b, err := json.Marshal(struct {
		AccountLogin string `json:"account_login,omitempty"`
	}{AccountLogin: truncateUTF8(accountLogin, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// volumeEventMetadata names where the Volume lives and its size. The data is never part of an event.
func volumeEventMetadata(environmentID, displayName string, sizeGB int32) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		DisplayName   string `json:"display_name,omitempty"`
		SizeGB        int32  `json:"size_gb,omitempty"`
	}{EnvironmentID: truncateUTF8(environmentID, maxAuditFieldBytes), DisplayName: truncateUTF8(displayName, maxAuditFieldBytes), SizeGB: sizeGB})
	if err != nil {
		return ""
	}
	return string(b)
}
