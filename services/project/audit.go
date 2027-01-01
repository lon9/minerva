package project

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/idfmt"
	"github.com/lon9/minerva/pkg/permcheck"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb, the
// same dotted shape as permission keys.
const (
	auditActionProjectCreate = "project.projects.create"
	auditActionProjectDelete = "project.projects.delete"
	auditActionProjectUpdate = "project.projects.update"
	// auditActionProjectUndelete records cancelling a pending deletion.
	auditActionProjectUndelete = "project.projects.undelete"

	// The cascade's own transitions (ADR-0074): the grace period ending, and
	// the last destination service finishing.
	auditActionProjectDeletionStarted = "project.projects.deletionStarted"
	auditActionProjectDeleted         = "project.projects.deleted"

	// auditSystemActorID is the actor of events no caller triggers.
	auditSystemActorID = "project-service"

	auditResourceProject = "project"

	// Environment and service enablement operations (IMP-26, CF-31). They are
	// recorded with every outcome, like the Project operations above.
	auditActionEnvironmentCreate = "project.environments.create"
	auditActionEnvironmentUpdate = "project.environments.update"
	auditActionEnvironmentDelete = "project.environments.delete"
	auditActionServiceEnable     = "project.services.enable"
	auditActionServiceDisable    = "project.services.disable"

	// Task operations (ADR-0157). expired and closed are the sweeper's.
	auditActionTaskCreate       = "project.tasks.create"
	auditActionTaskExtend       = "project.tasks.extend"
	auditActionTaskClose        = "project.tasks.close"
	auditActionTaskExpired      = "project.tasks.expired"
	auditActionTaskAgentRemoved = "project.tasks.agentRemoved"
	auditActionTaskClosed       = "project.tasks.closed"

	auditResourceTask        = "task"
	auditResourceEnvironment = "environment"
	auditResourceService     = "service"
)

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record Project create and delete
// operations (audit-log-design.md 1.1節). Without it, or with a nil recorder,
// nothing is recorded. Recording never changes an RPC's result:
// auditlog.Recorder.Record neither blocks nor fails.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithLogger makes the Server log requirePermission's CheckPermission
// failures through l instead of slog.Default(). A nil l is a no-op.
func WithLogger(l *slog.Logger) ServerOption {
	return func(s *Server) {
		if l != nil {
			s.logger = l
		}
	}
}

// recordProjectEvent records one operation on projectID, attributed to the
// caller identified by req's ForwardAuth headers. A request with no
// identifiable caller is not recorded: such a request was rejected before it
// reached the operation, and an event needs an actor.
func (s *Server) recordProjectEvent(ctx context.Context, action, projectID string, outcome auditlog.Outcome, metadata string) {
	s.recordResourceEvent(ctx, auditTarget{action: action, resourceType: auditResourceProject, projectID: projectID, resourceID: projectID}, outcome, metadata)
}

// auditTarget names what an operation acted on: the audit action, the kind and
// ID of the resource, and the Project it belongs to (the event's scope).
type auditTarget struct {
	action       string
	resourceType string
	projectID    string
	resourceID   string
}

func (s *Server) recordResourceEvent(ctx context.Context, t auditTarget, outcome auditlog.Outcome, metadata string) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	s.audit.Record(ctx, auditlog.Event{
		ProjectID:    t.projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       t.action,
		ResourceType: t.resourceType,
		ResourceID:   t.resourceID,
		Outcome:      outcome,
		// The client is which application acted for the caller, so it goes in
		// whatever the outcome: which client got refused is the interesting part.
		Metadata: auditlog.MetadataWithClientID(metadata, c.ClientID),
	})
}

// recordRequested records an attempt whose project_id came from the request.
// Like recordDeleteAttempt, it records only an ID shaped like a real Project:
// a refused caller controls the value, and it must not open arbitrary scopes.
// A resource ID that came from the request is bounded the same way as a name.
func (s *Server) recordRequested(ctx context.Context, t auditTarget, outcome auditlog.Outcome) {
	if !auditlog.ValidProjectID(t.projectID) {
		return
	}
	t.projectID = strings.ToLower(t.projectID)
	t.resourceID = truncateUTF8(t.resourceID, maxAuditNameBytes)
	s.recordResourceEvent(ctx, t, outcome, "")
}

// recordRefusal records a requirePermission refusal. An error that is not a
// refusal (no identifiable caller) is not recorded.
func (s *Server) recordRefusal(ctx context.Context, t auditTarget, err error) {
	if outcome, ok := permissionRefusalOutcome(err); ok {
		s.recordRequested(ctx, t, outcome)
	}
}

// recordResult records the outcome of the operation itself: success, or error
// when the service refused or failed.
func (s *Server) recordResult(ctx context.Context, t auditTarget, err error) {
	outcome := auditlog.OutcomeSuccess
	if err != nil {
		outcome = auditlog.OutcomeError
	}
	s.recordRequested(ctx, t, outcome)
}

// maxAuditNameBytes bounds the project name copied into an event's metadata.
// Project names have no length limit, and the writer refuses an event whose
// metadata is over 16 KiB (never resent), so an unbounded name would let a
// caller create a project whose create event is never stored.
const maxAuditNameBytes = 256

// projectNameMetadata is the action-specific metadata of a create or update
// event: the name the Project was created with or renamed to. The
// name is caller-controlled, so it is bounded and JSON-encoded rather than
// concatenated.
func projectNameMetadata(name string) string {
	b, err := json.Marshal(struct {
		Name string `json:"name"`
	}{Name: truncateUTF8(name, maxAuditNameBytes)})
	if err != nil {
		return ""
	}
	return string(b)
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	return idfmt.TruncateUTF8(s, max)
}

// recordDeleteAttempt records a DeleteProject attempt. Unlike a create, the
// project_id here comes from the request, and a denied caller controls it, so it
// is recorded only when it has the shape of a real project ID: otherwise any
// principal could write events under arbitrary scopes (junk rows, retention
// cache keys and queue slots) just by being refused.
func (s *Server) recordDeleteAttempt(ctx context.Context, projectID string, outcome auditlog.Outcome) {
	if !auditlog.ValidProjectID(projectID) {
		return
	}
	// ValidProjectID accepts either case, and Postgres stores a uuid in lowercase:
	// the event goes under the form a tenant's own queries use.
	s.recordProjectEvent(ctx, auditActionProjectDelete, strings.ToLower(projectID), outcome, "")
}

// recordUpdateAttempt records an UpdateProject attempt with the requested name,
// under the same project_id shape check as recordDeleteAttempt.
func (s *Server) recordUpdateAttempt(ctx context.Context, projectID, name string, outcome auditlog.Outcome) {
	if !auditlog.ValidProjectID(projectID) {
		return
	}
	s.recordProjectEvent(ctx, auditActionProjectUpdate, strings.ToLower(projectID), outcome, projectNameMetadata(name))
}

// recordUndeleteAttempt records an UndeleteProject attempt, with the same
// project_id shape check as recordDeleteAttempt.
func (s *Server) recordUndeleteAttempt(ctx context.Context, projectID string, outcome auditlog.Outcome) {
	if !auditlog.ValidProjectID(projectID) {
		return
	}
	s.recordProjectEvent(ctx, auditActionProjectUndelete, strings.ToLower(projectID), outcome, "")
}

// permissionRefusalOutcome maps an error from requirePermission to the outcome
// to audit. ok is false when the request never identified its caller, which is
// not audited. permcheck.ErrCheckFailed distinguishes the check itself failing
// (an unreachable Node Agent or IAM Authz) from a decision that the caller
// lacks the permission: the RPC fails closed either way, but the audit trail
// must not read an outage as the caller being refused.
func permissionRefusalOutcome(err error) (outcome auditlog.Outcome, ok bool) {
	switch {
	case errors.Is(err, permcheck.ErrCheckFailed):
		return auditlog.OutcomeError, true
	case connect.CodeOf(err) == connect.CodePermissionDenied:
		return auditlog.OutcomeDenied, true
	default:
		return "", false
	}
}
