package pubsub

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
	auditActionTopicCreate        = "pubsub.topics.create"
	auditActionTopicUpdate        = "pubsub.topics.update"
	auditActionTopicDelete        = "pubsub.topics.delete"
	auditActionSubscriptionCreate = "pubsub.subscriptions.create"
	auditActionSubscriptionUpdate = "pubsub.subscriptions.update"
	auditActionSubscriptionDelete = "pubsub.subscriptions.delete"
	auditActionCredentialsIssue   = "pubsub.credentials.issue"
	auditActionCredentialsRevoke  = "pubsub.credentials.revoke"
	auditActionMessagePublish     = "pubsub.messages.publish"
	auditActionAccountSuspend     = "pubsub.accounts.suspend"
	auditActionAccountResume      = "pubsub.accounts.resume"

	auditResourceTopic        = "topic"
	auditResourceSubscription = "subscription"
	auditResourceCredential   = "credential"
	auditResourceAccount      = "account"
)

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event over 16 KiB and never resends it.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the tenant Server record its write operations. A nil
// recorder is a no-op. Recording never changes an RPC's result:
// auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = auditor{rec: r}
		}
	}
}

// PlatformOption configures optional PlatformServer collaborators.
type PlatformOption func(*PlatformServer)

// WithPlatformAudit makes the PlatformServer record suspend and resume
// operations under the affected Project. A nil recorder is a no-op.
func WithPlatformAudit(r auditlog.Recorder) PlatformOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.audit = auditor{rec: r}
		}
	}
}

// auditor records successful operations. The zero value records nothing.
type auditor struct{ rec auditlog.Recorder }

// record attributes the event to the caller identified by req's ForwardAuth
// headers. A request with no identifiable caller was rejected before the
// operation ran, and an event needs an actor, so it is not recorded.
func (a auditor) record(ctx context.Context, projectID, action, resourceType, resourceID, metadata string) {
	if a.rec == nil {
		return
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	a.rec.Record(ctx, auditlog.Event{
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

// auditMetadata JSON-encodes caller-controlled fields, bounded, rather than
// concatenating them. Empty values are omitted, and no fields yields "".
func auditMetadata(fields map[string]string) string {
	bounded := make(map[string]string, len(fields))
	for k, v := range fields {
		if v != "" {
			bounded[k] = idfmt.TruncateUTF8(v, maxAuditFieldBytes)
		}
	}
	if len(bounded) == 0 {
		return ""
	}
	b, err := json.Marshal(bounded)
	if err != nil {
		return ""
	}
	return string(b)
}
