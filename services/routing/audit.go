package routing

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
	auditActionDomainCreate       = "routing.customdomains.create"
	auditActionDomainDelete       = "routing.customdomains.delete"
	auditActionDomainUpdate       = "routing.customdomains.update"
	auditActionDomainForceRelease = "routing.customdomains.forceRelease"
	auditActionDomainActivate     = "routing.customdomains.activate"
	auditActionDomainTakeOver     = "routing.customdomains.takeOver"
	auditActionDomainTakenOver    = "routing.customdomains.takenOver"
	auditActionHostnameBlock      = "routing.blockedhostnames.block"
	auditActionHostnameUnblock    = "routing.blockedhostnames.unblock"

	auditResourceDomain  = "custom_domain"
	auditResourceBlocked = "blocked_hostname"
)

// SystemActorID attributes events that routing-admin's own workers cause (no
// caller exists): ACTIVE transitions and hostname takeovers. They are recorded
// as a service_account actor; the audit log has no separate system actor type.
const SystemActorID = "routing-admin"

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata: the writer refuses an event over 16 KiB and never resends it.
const maxAuditFieldBytes = 256

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the tenant Server record custom domain create and
// delete operations. A nil recorder is a no-op. Recording never changes an
// RPC's result: auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = auditor{rec: r}
		}
	}
}

// PlatformOption configures optional PlatformServer collaborators.
type PlatformOption func(*PlatformServer)

// WithPlatformAudit makes the PlatformServer record force-release and
// block/unblock operations. A force release is recorded under the owning
// Project; a blocked hostname has no Project, so it is recorded under
// internalProjectID, the platform-scope Project. A nil recorder is a no-op.
func WithPlatformAudit(r auditlog.Recorder, internalProjectID string) PlatformOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.audit = auditor{rec: r}
			s.internalProjectID = internalProjectID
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
// concatenating them. Empty values are omitted.
func auditMetadata(fields map[string]string) string {
	bounded := make(map[string]string, len(fields))
	for k, v := range fields {
		if v != "" {
			bounded[k] = idfmt.TruncateUTF8(v, maxAuditFieldBytes)
		}
	}
	b, err := json.Marshal(bounded)
	if err != nil {
		return ""
	}
	return string(b)
}

// recordSystem records a successful event caused by a background worker.
func recordSystem(ctx context.Context, rec auditlog.Recorder, projectID, action, domainID, metadata string) {
	if rec == nil {
		return
	}
	rec.Record(ctx, auditlog.Event{
		ProjectID:    projectID,
		ActorType:    auditlog.ActorServiceAccount,
		ActorID:      SystemActorID,
		Action:       action,
		ResourceType: auditResourceDomain,
		ResourceID:   domainID,
		Outcome:      auditlog.OutcomeSuccess,
		Metadata:     metadata,
	})
}
