package release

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
	auditActionReleaseCreate   = "release.releases.create"
	auditActionReleasePromote  = "release.releases.promote"
	auditActionReleaseRollback = "release.releases.rollback"

	auditResourceRelease = "release"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event whose metadata exceeds 16 KiB and never
// resends it.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record successful Create/Promote/Rollback
// calls. Without it, or with a nil recorder, nothing is recorded. Recording
// never changes an RPC's result: auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation on a Release, attributed to the
// caller in req's ForwardAuth headers and scoped to projectID. A request with
// no identifiable caller is not recorded: an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, projectID, action string, r *paasv1beta1.Release) {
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
		ResourceType: auditResourceRelease,
		ResourceID:   r.Name,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     auditlog.MetadataWithClientID(releaseEventMetadata(r), c.ClientID),
	})
}

func releaseEventMetadata(r *paasv1beta1.Release) string {
	b, err := json.Marshal(struct {
		EnvironmentID string `json:"environment_id"`
		ApplicationID string `json:"application_id"`
		BuildID       string `json:"build_id"`
		RolloutType   string `json:"rollout_type"`
	}{
		EnvironmentID: truncateUTF8(r.Labels[paasv1beta1.LabelEnvironmentID], maxAuditFieldBytes),
		ApplicationID: truncateUTF8(r.Spec.ApplicationRef, maxAuditFieldBytes),
		BuildID:       truncateUTF8(r.Spec.BuildRef, maxAuditFieldBytes),
		RolloutType:   string(r.Spec.RolloutStrategy.Type),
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
