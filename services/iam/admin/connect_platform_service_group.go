package admin

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// predefinedRoleType is repo.Role.Type of a role a service registers through its
// catalog; only these can be granted to a service group (ADR-0098 Decision 3).
const predefinedRoleType = "predefined"

var (
	// ErrServiceGroupNotSet means the calling ServiceAccount was registered
	// without a service_group, so there is no group to grant to.
	ErrServiceGroupNotSet = errors.New("admin: the calling service account belongs to no service (register it with a service_group)")

	// ErrRoleNotGrantable means the requested role is not one the calling service
	// declared grantable, or is not a predefined role at all.
	ErrRoleNotGrantable = errors.New("admin: the role is not among the calling service's declared grantable predefined roles")

	// ErrServiceDeclarationMissing means the calling service's catalog has not
	// been pulled yet, so IAM holds no declaration to check the role against.
	ErrServiceDeclarationMissing = errors.New("admin: the calling service has no declared grantable roles yet (initialize its catalog)")

	// ErrGrantableRoleNotSeeded is the predefined-role counterpart of
	// ErrAdminRoleNotSeeded: granting a role that carries no permission yet would
	// let the service "succeed" while unable to act.
	ErrGrantableRoleNotSeeded = errors.New("admin: the role has no permissions - the service's catalog has not been registered yet")
)

// platformServiceGroups is the subset of *ServiceGroupService
// GrantRoleToServiceGroup and Join/LeaveServiceGroup need.
type platformServiceGroups interface {
	Ensure(ctx context.Context, service string) (string, error)
	Join(ctx context.Context, service, serviceAccountID string) error
	Leave(ctx context.Context, service, serviceAccountID string) error
}

// GrantRoleToServiceGroup binds roleName on projectID to the service group of the
// authenticated caller (ADR-0098). Like ADR-0030's self-grant it never takes the
// grantee from the request: the caller's registry row names the service it
// belongs to, and the binding goes to that service's group, so a per-cluster
// ServiceAccount and the control-plane one share one RoleBinding per Project.
//
// The role must be a predefined role that the caller's service listed in the
// grantable_roles of its DescribeCatalog; this keeps a compromised trusted
// service from naming an arbitrary role (a basic role included).
//
// Audited as a role binding creation. A refused call is recorded too, since a
// service reaching for a role it did not declare is the event most worth having.
func (s *PlatformServer) GrantRoleToServiceGroup(ctx context.Context, req *iamv1.GrantRoleToServiceGroupRequest) (_ *iamv1.RoleBinding, err error) {
	projectID, roleName := req.GetProjectId(), req.GetRoleName()
	rec := auditRecord{
		action: auditActionRoleBindingCreate, resourceType: auditResourceRoleBinding, projectID: projectID,
		metadata: auditMetadata(map[string]any{"role_name": truncateUTF8(roleName, maxAuditFieldBytes)}),
	}
	defer s.settleAudit(ctx, &rec, &err)
	caller, err := s.requireTrustedSystemService(ctx)
	if err != nil {
		return nil, err
	}
	if projectID == "" || roleName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "admin: grant role to service group: project_id and role_name must not be empty")
	}

	service, role, err := s.resolveGrantableRole(ctx, caller, roleName)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	groupID, err := s.serviceGroups.Ensure(ctx, service)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}

	grantee := rbac.Principal{Type: rbac.PrincipalGroup, ID: groupID}
	rec.metadata = roleBindingMetadata(grantee, role.ID)
	id, err := s.roleBindings.Create(ctx, rbac.RoleBinding{ProjectID: projectID, Principal: grantee, RoleID: role.ID})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = id
	return &iamv1.RoleBinding{
		RoleBindingId: id,
		ProjectId:     projectID,
		Principal:     principalpb.ToProto(grantee),
		RoleId:        role.ID,
	}, nil
}

// resolveGrantableRole returns the service the caller belongs to and roleName's
// role, after checking that the service declared it grantable, that it is a
// predefined role, and that it already carries permissions. Shared by
// GrantRoleToServiceGroup and GrantRoleToProjectAgent so both refuse the same things.
func (s *PlatformServer) resolveGrantableRole(ctx context.Context, caller rbac.Principal, roleName string) (string, repo.Role, error) {
	service, err := s.callerServiceGroup(ctx, caller)
	if err != nil {
		return "", repo.Role{}, err
	}
	if err := s.requireGrantable(ctx, service, roleName); err != nil {
		return "", repo.Role{}, err
	}
	role, err := s.catalog.GetRoleByName(ctx, roleName)
	if err != nil {
		return "", repo.Role{}, err
	}
	if role.Type != predefinedRoleType {
		return "", repo.Role{}, fmt.Errorf("%w: %q is a %s role", ErrRoleNotGrantable, roleName, role.Type)
	}
	if role.Permissions.IsEmpty() {
		return "", repo.Role{}, fmt.Errorf("%w: %q", ErrGrantableRoleNotSeeded, roleName)
	}
	return service, role, nil
}

// callerServiceGroup returns the service the calling ServiceAccount belongs to.
func (s *PlatformServer) callerServiceGroup(ctx context.Context, caller rbac.Principal) (string, error) {
	row, err := s.trustedSystemServices.GetByServiceAccountID(ctx, caller.ID)
	if errors.Is(err, repo.ErrNotFound) {
		return "", ErrServiceGroupNotSet
	}
	if err != nil {
		return "", err
	}
	if row.ServiceGroup == nil || *row.ServiceGroup == "" {
		return "", ErrServiceGroupNotSet
	}
	return *row.ServiceGroup, nil
}

// requireGrantable checks roleName against what service declared grantable.
func (s *PlatformServer) requireGrantable(ctx context.Context, service, roleName string) error {
	declared, err := s.trustedSystemServices.GrantableRoles(ctx, service)
	if errors.Is(err, repo.ErrNotFound) {
		return ErrServiceDeclarationMissing
	}
	if err != nil {
		return err
	}
	if !slices.Contains(declared, roleName) {
		return fmt.Errorf("%w: %q is not declared by %q", ErrRoleNotGrantable, roleName, service)
	}
	return nil
}

// JoinServiceGroup makes an ordinary ServiceAccount a member of service's group
// (ADR-0151). Unlike RegisterTrustedSystemService it does not trust the account:
// it gains only the roles bound to the group. Operator only, because a member
// receives every grant the service makes to its group.
func (s *PlatformServer) JoinServiceGroup(ctx context.Context, req *iamv1.JoinServiceGroupRequest) (_ *iamv1.JoinServiceGroupResponse, err error) {
	rec := s.serviceGroupMembershipRecord(auditActionServiceGroupJoin, req.GetServiceAccountId(), req.GetService())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := requireServiceGroupMembershipFields(req.GetServiceAccountId(), req.GetService()); err != nil {
		return nil, err
	}
	if err := s.serviceGroups.Join(ctx, req.GetService(), req.GetServiceAccountId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.JoinServiceGroupResponse{}, nil
}

// LeaveServiceGroup removes the ServiceAccount from service's group. Idempotent.
func (s *PlatformServer) LeaveServiceGroup(ctx context.Context, req *iamv1.LeaveServiceGroupRequest) (_ *iamv1.LeaveServiceGroupResponse, err error) {
	rec := s.serviceGroupMembershipRecord(auditActionServiceGroupLeave, req.GetServiceAccountId(), req.GetService())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := requireServiceGroupMembershipFields(req.GetServiceAccountId(), req.GetService()); err != nil {
		return nil, err
	}
	if err := s.serviceGroups.Leave(ctx, req.GetService(), req.GetServiceAccountId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.LeaveServiceGroupResponse{}, nil
}

func (s *PlatformServer) serviceGroupMembershipRecord(action, serviceAccountID, service string) auditRecord {
	rec := s.platformScopeRecord(action, auditResourceServiceAccount, serviceAccountID)
	rec.metadata = auditMetadata(map[string]any{"service": truncateUTF8(service, maxAuditFieldBytes)})
	return rec
}

// requireServiceGroupMembershipFields runs after the Operator check, so that a
// refused caller learns nothing about what is valid.
func requireServiceGroupMembershipFields(serviceAccountID, service string) error {
	if serviceAccountID == "" || service == "" {
		return connect.NewError(connect.CodeInvalidArgument, "admin: service group membership: service_account_id and service must not be empty")
	}
	return nil
}
