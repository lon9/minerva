package organization

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb,
// the same dotted shape services/project/audit.go uses.
const (
	auditActionOrganizationCreate = "organization.organizations.create"
	auditActionMemberAdd          = "organization.members.create"
	auditActionMemberRemove       = "organization.members.delete"

	auditResourceOrganization = "organization"
	auditResourceMember       = "organization_member"
)

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithLogger makes the Server log the detail of errors connectError does not
// recognise through l instead of slog.Default(). A nil l is a no-op.
func WithLogger(l *slog.Logger) ServerOption {
	return func(s *Server) {
		if l != nil {
			s.logger = l
		}
	}
}

// WithAuditRecorder makes the Server record Organization create and
// membership-change operations (docs/todo/organization-service-implementation-todo.md
// Phase 4). Without it, or with a nil recorder, nothing is recorded.
// Recording never changes an RPC's result: auditlog.Recorder.Record neither
// blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// recordEvent records one successful operation, attributed to the caller
// identified by req's ForwardAuth headers and scoped to
// s.internalProjectID: Organization sits above Project in the resource
// hierarchy (ADR-0058), so unlike services/project's own events there is no
// tenant project_id to carry - every event here is recorded under the
// platform-scope internal Project instead, the same fixed scope
// services/iam/admin's platform-scope RPCs use. A request with no
// identifiable caller is not recorded: such a request was rejected before
// reaching the operation, and an event needs an actor.
func (s *Server) recordEvent(ctx context.Context, action, resourceType, resourceID, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    s.internalProjectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Outcome:      auditlog.OutcomeSuccess,
		// The client is which application acted for the caller, mirroring
		// services/project/audit.go's recordProjectEvent exactly.
		Metadata: auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// maxAuditFieldBytes bounds caller-controlled strings copied into an event's
// metadata, mirroring services/project/audit.go's maxAuditNameBytes: the
// writer refuses an event whose metadata exceeds 16 KiB and never resends
// it, so an unbounded field would let a caller create an Organization or add
// a member whose event is silently lost.
const maxAuditFieldBytes = 256

// organizationCreateMetadata is the action-specific metadata of a create
// event. The name is caller-controlled, so it is bounded and JSON-encoded
// rather than concatenated (mirrors projectCreateMetadata).
func organizationCreateMetadata(name string) string {
	b, err := json.Marshal(struct {
		Name string `json:"name"`
	}{Name: truncateUTF8(name, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// memberEventMetadata is the action-specific metadata of a member add/remove
// event: the affected principal_id, and, for an add, the granted role.
// organization_members has no single-column ID for a membership row, so
// resourceID (see the call sites) is the Organization; the principal is
// carried here instead.
func memberEventMetadata(principalID, role string) string {
	b, err := json.Marshal(struct {
		PrincipalID string `json:"principal_id"`
		Role        string `json:"role,omitempty"`
	}{PrincipalID: truncateUTF8(principalID, maxAuditFieldBytes), Role: truncateUTF8(role, maxAuditFieldBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune,
// mirroring services/project/audit.go's identical helper.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}
