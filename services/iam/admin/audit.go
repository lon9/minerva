package admin

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/auditlog/auditcaller"
	"github.com/lon9/minerva/pkg/permcheck"
)

// Audit action names (audit-log-design.md 4.1節): service.resource.verb, the
// same dotted shape as permission keys.
const (
	auditActionServiceAccountCreate    = "iam.serviceaccounts.create"
	auditActionServiceAccountDelete    = "iam.serviceaccounts.delete"
	auditActionServiceAccountRotateKey = "iam.serviceaccounts.rotateKey"

	auditActionWorkloadIdentityBindingCreate = "iam.workloadidentitybindings.create"
	auditActionWorkloadIdentityBindingDelete = "iam.workloadidentitybindings.delete"
	auditResourceWorkloadIdentityBinding     = "workload_identity_binding"

	auditActionGroupCreate           = "iam.groups.create"
	auditActionGroupDelete           = "iam.groups.delete"
	auditActionGroupMemberAdd        = "iam.groupmembers.create"
	auditActionGroupMemberRemove     = "iam.groupmembers.delete"
	auditActionRoleCreate            = "iam.roles.create"
	auditActionRoleUpdate            = "iam.roles.update"
	auditActionRoleDelete            = "iam.roles.delete"
	auditActionRoleBindingCreate     = "iam.rolebindings.create"
	auditActionRoleBindingDelete     = "iam.rolebindings.delete"
	auditActionAccessRequestApprove  = "iam.accessrequests.approve"
	auditActionAccessRequestReject   = "iam.accessrequests.reject"
	auditActionAccessRequestCreate   = "iam.accessrequests.create"
	auditActionAccessRequestWithdraw = "iam.accessrequests.withdraw"

	// Platform scope (audit-log-design.md 1.1節): recorded under the internal
	// project, and only ever by an Operator.
	auditActionOperatorGrant                                = "iam.operators.grant"
	auditActionOperatorRevoke                               = "iam.operators.revoke"
	auditActionUserDeactivate                               = "iam.users.deactivate"
	auditActionUserReactivate                               = "iam.users.reactivate"
	auditActionTrustedSystemServiceRegister                 = "iam.trustedsystemservices.register"
	auditActionTrustedSystemServiceRevoke                   = "iam.trustedsystemservices.revoke"
	auditActionTrustedSystemServiceSetNotificationRecipient = "iam.trustedsystemservices.setOperatorNotificationRecipient"
	auditActionServiceGroupJoin                             = "iam.servicegroups.join"
	auditActionServiceGroupLeave                            = "iam.servicegroups.leave"
	auditActionInternalServiceAccountCreate                 = "iam.internalserviceaccounts.create"
	auditActionInternalServiceAccountRotateSec              = "iam.internalserviceaccounts.rotateSecret"

	auditResourceServiceAccount       = "service_account"
	auditResourceGroup                = "group"
	auditResourceRole                 = "role"
	auditResourceRoleBinding          = "role_binding"
	auditResourceAccessRequest        = "access_request"
	auditResourceOperator             = "operator"
	auditResourceUser                 = "user"
	auditResourceTrustedSystemService = "trusted_system_service"
)

// Bounds on caller-controlled values copied into an event's metadata. The
// writer refuses metadata over 16 KiB and the sender never resends a refused
// event, so an unbounded name or key list would let a caller make its own event
// vanish. These bound the raw values; JSON turns each of <, > and & into a
// 6-byte escape, so a list of keys is also checked against maxAuditKeysJSONBytes
// once encoded (see permissionKeysMetadata).
const (
	maxAuditFieldBytes     = 256
	maxAuditPermissionKeys = 64
	maxAuditKeyBytes       = 128
	maxAuditKeysJSONBytes  = 8 << 10
)

// settleAudit is Server.settleAudit for PlatformServer's handlers. None of them
// records ahead of its return, so unlike Server's it has no settled check.
func (s *PlatformServer) settleAudit(ctx context.Context, rec *auditRecord, errp *error) {
	recordAuditEvent(ctx, s.audit, rec, *errp)
}

// auditRecord describes one audited RPC. A handler creates it when it starts,
// fills in what it learns (the project once a lookup has found it, the resource
// ID once a create has made one), and defers settleAudit so that every way out
// of the handler is recorded exactly once.
type auditRecord struct {
	action       string
	resourceType string
	resourceID   string
	projectID    string
	metadata     string

	settled bool
}

// settleAudit records rec with the outcome implied by *errp, the error the
// handler is returning. It is deferred with a pointer to the handler's named
// error result. A handler that has already recorded (see recordAudit) is not
// recorded again.
func (s *Server) settleAudit(ctx context.Context, rec *auditRecord, errp *error) {
	if rec.settled {
		return
	}
	s.recordAudit(ctx, rec, *errp)
}

// recordAudit records rec, attributed to the caller identified by req's
// ForwardAuth headers, and marks it settled. Nothing is recorded when:
//   - the request has no identifiable caller: it was rejected before it reached
//     the operation, and an event needs an actor;
//   - the project is unknown (a lookup found nothing) or is not the shape of a
//     real project ID: a refused caller controls the project_id of a Create, and
//     could otherwise write events under arbitrary scopes.
//
// Use it directly, with the mutation's own error, when the handler can still
// fail after the mutation has happened (building the response).
func (s *Server) recordAudit(ctx context.Context, rec *auditRecord, err error) {
	recordAuditEvent(ctx, s.audit, rec, err)
}

// recordAuditEvent is what Server and PlatformServer share: the rules above, for
// whichever recorder the server was given.
func recordAuditEvent(ctx context.Context, recorder auditlog.Recorder, rec *auditRecord, err error) {
	rec.settled = true
	if !auditlog.ValidProjectID(rec.projectID) {
		return
	}
	// ValidProjectID accepts either case, and Postgres stores a uuid in lowercase:
	// the event goes under the form a tenant's own queries use.
	rec.projectID = strings.ToLower(rec.projectID)
	c, cerr := callerFromRequest(ctx)
	if cerr != nil {
		return
	}
	actorType := auditcaller.ActorType(c)
	recorder.Record(ctx, auditlog.Event{
		ProjectID:    rec.projectID,
		ActorType:    actorType,
		ActorID:      c.Principal.ID,
		Action:       rec.action,
		ResourceType: rec.resourceType,
		ResourceID:   rec.resourceID,
		Outcome:      auditOutcome(err),
		// The client is which application acted for the caller, so it goes in
		// whatever the outcome: which client got refused is the interesting part.
		Metadata: auditlog.MetadataWithClientID(rec.metadata, c.ClientID),
	})
}

// auditOutcome maps the error an audited RPC is returning to the outcome to
// record. permcheck.ErrCheckFailed distinguishes requirePermission's check
// itself failing (an unreachable Node Agent or IAM Authz) from a decision
// that the caller lacks the permission: the RPC fails closed either way, but
// the audit trail must not read an outage as the caller being refused.
func auditOutcome(err error) auditlog.Outcome {
	switch {
	case err == nil:
		return auditlog.OutcomeSuccess
	case errors.Is(err, permcheck.ErrCheckFailed):
		return auditlog.OutcomeError
	case connect.CodeOf(err) == connect.CodePermissionDenied:
		return auditlog.OutcomeDenied
	default:
		return auditlog.OutcomeError
	}
}

// platformScopeRecord starts the record of a platform-scope RPC. Its project is
// the fixed internal project, never a request field, so unlike a tenant-scope
// event a refused caller has no say in the scope. resourceID is what the request
// names; it is recorded on a refused or failed call too.
func (s *PlatformServer) platformScopeRecord(action, resourceType, resourceID string) auditRecord {
	return auditRecord{
		action:       action,
		resourceType: resourceType,
		resourceID:   truncateUTF8(resourceID, maxAuditFieldBytes),
		projectID:    s.internalServiceAccountProjectID,
	}
}
