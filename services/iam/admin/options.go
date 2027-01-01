package admin

import (
	"context"
	"log/slog"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
)

// ServerOption configures optional Server collaborators.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record its tenant-scope changes
// (audit-log-design.md 1.1節). Without it, or with a nil recorder, nothing is
// recorded. Recording never changes an RPC's result: auditlog.Recorder.Record
// neither blocks nor fails.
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

// trustedServiceAccountRegistry tells which of the given service accounts are
// registered trusted system services (*repo.TrustedSystemServiceRepository).
type trustedServiceAccountRegistry interface {
	FilterRegistered(ctx context.Context, serviceAccountIDs []string) ([]string, error)
}

// WithTrustedServiceAccounts makes the Server treat RoleBindings of trusted
// system service accounts as system-managed: ListRoleBindings marks them and
// DeleteRoleBinding refuses them, so a tenant cannot cut a trusted service off
// from the project it was granted into. Without it nothing is protected.
func WithTrustedServiceAccounts(r trustedServiceAccountRegistry) ServerOption {
	return func(s *Server) { s.trustedAccounts = r }
}

// WithRoleBindingValidation makes CreateRoleBinding verify that the principal
// and the role exist, that both ids are UUIDs, and that a custom role is bound
// only in its own Project. role_bindings.principal_id has no foreign key, so
// without it a typo or a deleted principal leaves a dangling binding. It uses
// the Server's own user, service account, group and role services, so those
// must be non-nil when it is set (cmd/iam-admin always does). It also turns on
// the held-permission checks of CreateCustomRole, UpdateCustomRole and
// AddGroupMember (IMP-24): none can grant a permission the caller lacks.
func WithRoleBindingValidation(groups ancestorGroups) ServerOption {
	return func(s *Server) { s.validateBindingTargets, s.ancestors = true, groups }
}

// ancestorGroups tells which groups transitively contain a principal
// (*repo.GroupRepository).
type ancestorGroups interface {
	ResolveAncestorGroupIDs(ctx context.Context, principal rbac.Principal) ([]string, error)
}

// groupsInProject tells which of the given groups belong to a Project
// (*repo.GroupRepository).
type groupsInProject interface {
	FilterInProject(ctx context.Context, projectID string, groupIDs []string) ([]string, error)
}

// WithServiceGroups makes the Server treat RoleBindings of the per-service
// groups (ADR-0098) as system-managed, like those of trusted service accounts.
// Those groups are exactly the groups of the internal Project, so
// internalProjectID is what identifies them. Without it nothing is protected.
func WithServiceGroups(g groupsInProject, internalProjectID string) ServerOption {
	return func(s *Server) {
		s.serviceGroups = g
		s.internalProjectID = internalProjectID
	}
}

// PlatformServerOption configures optional PlatformServer collaborators.
type PlatformServerOption func(*PlatformServer)

// WithPlatformLogger makes the PlatformServer log the detail of errors it does
// not map to a specific status through l instead of slog.Default(). A nil l is
// a no-op.
func WithPlatformLogger(l *slog.Logger) PlatformServerOption {
	return func(s *PlatformServer) {
		if l != nil {
			s.logger = l
		}
	}
}

// WithPlatformAuditRecorder makes the PlatformServer record the changes it makes
// to a tenant's project (audit-log-design.md 1.1節). Without it, or with a nil
// recorder, nothing is recorded. As with WithAuditRecorder, recording never
// changes an RPC's result.
func WithPlatformAuditRecorder(r auditlog.Recorder) PlatformServerOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithPlatformNotificationRecorder makes the PlatformServer publish
// notification events for the RPCs it hosts that affect a specific
// principal's or project's access (CreateAccessRequest, GrantOperator,
// RevokeOperator - notification_events.go). Without it, or with a nil
// recorder, nothing is published. Recording never changes an RPC's result:
// platformevents.Recorder.Record neither blocks nor fails.
func WithPlatformNotificationRecorder(r platformevents.Recorder) PlatformServerOption {
	return func(s *PlatformServer) {
		if r != nil {
			s.notifications = r
		}
	}
}

// WithOrganizationMembers scopes ListUsers to the members of the requested
// Organization, verified against Organization Service. Without it ListUsers is
// Unimplemented: an unscoped listing would let any caller read every
// Organization's users.
func WithOrganizationMembers(m organizationMembers) ServerOption {
	return func(s *Server) {
		s.orgMembers = m
	}
}

// WithPlatformUsers makes ListAllUsers (Operator-only, every user regardless of
// Organization) available. Without it, or with a nil u, ListAllUsers is
// Unimplemented.
func WithPlatformUsers(u platformUsers) PlatformServerOption {
	return func(s *PlatformServer) {
		s.users = u
	}
}

// WithPlatformClusterTrust makes CheckClusterTokenTrust available (ADR-0147).
// Without it, or with a nil c, it is Unimplemented.
func WithPlatformClusterTrust(c platformClusterTrust) PlatformServerOption {
	return func(s *PlatformServer) {
		s.clusterTrust = c
	}
}

// WithPlatformProjectAgents makes ResolveProjectAgent (trusted system service
// only, ADR-0132) available. Without it, or with a nil a, it is Unimplemented.
func WithPlatformProjectAgents(a platformProjectAgents) PlatformServerOption {
	return func(s *PlatformServer) {
		s.projectAgents = a
	}
}

// WithPlatformUserDeactivation makes DeactivateUser and ReactivateUser available
// (ADR-0139): users sets the flag, revoker ends the user's Hydra sessions and
// refresh tokens. Without it, or with a nil users, both are Unimplemented.
func WithPlatformUserDeactivation(users platformUserDeactivator, revoker hydraSessionRevoker) PlatformServerOption {
	return func(s *PlatformServer) {
		s.userDeactivator = users
		s.sessionRevoker = revoker
	}
}
