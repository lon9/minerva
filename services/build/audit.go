package build

import (
	"context"
	"encoding/json"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb.
const (
	auditActionBuildTrigger = "build.builds.create"
	auditActionBuildCancel  = "build.builds.cancel"
	auditActionSourceUpload = "build.sources.upload"

	auditResourceBuild = "build"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event whose metadata exceeds 16 KiB and never
// resends it.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful TriggerBuild calls.
// Without it, or with a nil recorder, nothing is recorded. Recording never
// changes an RPC's result: auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation on a Build, attributed to the
// caller in req's ForwardAuth headers and scoped to projectID. A request with
// no identifiable caller is not recorded: an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, projectID, action, buildID, metadata string) {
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
		ResourceType: auditResourceBuild,
		ResourceID:   buildID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

func buildEventMetadata(environmentID, applicationID, sourceType, repository string) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		ApplicationID string `json:"application_id,omitempty"`
		SourceType    string `json:"source_type"`
		Repository    string `json:"repository"`
	}{
		EnvironmentID: truncateUTF8(environmentID, maxAuditFieldBytes),
		ApplicationID: truncateUTF8(applicationID, maxAuditFieldBytes),
		SourceType:    sourceType,
		Repository:    truncateUTF8(repository, maxAuditFieldBytes),
	})
	if err != nil {
		return ""
	}
	return string(b)
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}
