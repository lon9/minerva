package admin

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// CreateRoleBinding always goes through the normal CheckPermission path
// (ADR-0025 supersedes ADR-0020's bootstrap-bypass exception here entirely -
// an internal system service bootstrapping a RoleBinding without an
// existing grant now calls PlatformServer.GrantProjectAdminRole or GrantRoleToServiceGroup instead,
// see connect_platform_role_binding.go).
func (s *Server) CreateRoleBinding(ctx context.Context, req *iamv1.CreateRoleBindingRequest) (_ *iamv1.RoleBinding, err error) {
	binding := rbac.RoleBinding{
		ProjectID: req.GetProjectId(),
		Principal: principalpb.FromProto(req.GetPrincipal()),
		RoleID:    req.GetRoleId(),
	}
	rec := auditRecord{
		action: auditActionRoleBindingCreate, resourceType: auditResourceRoleBinding, projectID: binding.ProjectID,
		metadata: roleBindingMetadata(binding.Principal, binding.RoleID),
	}
	defer s.settleAudit(ctx, &rec, &err)
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRoleBindingCreate); err != nil {
		return nil, err
	}
	if err := s.checkRoleBindingTarget(ctx, binding); err != nil {
		return nil, err
	}
	id, err := s.roleBindings.Create(ctx, binding)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = id
	s.recordRoleBindingCreatedEvent(ctx, binding.Principal)
	return &iamv1.RoleBinding{
		RoleBindingId: id,
		ProjectId:     binding.ProjectID,
		Principal:     principalpb.ToProto(binding.Principal),
		RoleId:        binding.RoleID,
	}, nil
}

func (s *Server) DeleteRoleBinding(ctx context.Context, req *iamv1.DeleteRoleBindingRequest) (_ *iamv1.DeleteRoleBindingResponse, err error) {
	rec := auditRecord{action: auditActionRoleBindingDelete, resourceType: auditResourceRoleBinding}
	defer s.settleAudit(ctx, &rec, &err)
	binding, err := s.roleBindings.Get(ctx, req.GetRoleBindingId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// What was bound is recorded even when the call is refused: it is the
	// looked-up record, not the caller's claim.
	rec.projectID, rec.resourceID, rec.metadata = binding.ProjectID, binding.ID, roleBindingMetadata(binding.Principal, binding.RoleID)
	if err := s.requirePermission(ctx, binding.ProjectID, PermissionRoleBindingDelete); err != nil {
		return nil, err
	}
	managed, err := s.systemManagedBindings(ctx, []repo.RoleBinding{binding})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if managed[binding.ID] {
		return nil, s.connectError(ctx, ErrSystemManagedRoleBinding)
	}
	if err := s.roleBindings.Delete(ctx, req.GetRoleBindingId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordRoleBindingDeletedEvent(ctx, binding.Principal)
	return &iamv1.DeleteRoleBindingResponse{}, nil
}

func (s *Server) ListRoleBindings(ctx context.Context, req *iamv1.ListRoleBindingsRequest) (*iamv1.ListRoleBindingsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRoleBindingRead); err != nil {
		return nil, err
	}
	bindings, nextPageToken, err := s.roleBindings.List(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	managed, err := s.systemManagedBindings(ctx, bindings)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoBindings := make([]*iamv1.RoleBinding, len(bindings))
	for i, b := range bindings {
		protoBindings[i] = roleBindingToProto(b)
		protoBindings[i].SystemManaged = managed[b.ID]
	}
	return &iamv1.ListRoleBindingsResponse{RoleBindings: protoBindings, NextPageToken: nextPageToken}, nil
}

func roleBindingToProto(b repo.RoleBinding) *iamv1.RoleBinding {
	return &iamv1.RoleBinding{
		RoleBindingId: b.ID,
		ProjectId:     b.ProjectID,
		Principal:     principalpb.ToProto(b.Principal),
		RoleId:        b.RoleID,
		CreateTime:    timestamppb.New(b.CreatedAt),
	}
}

// ErrSystemManagedRoleBinding is returned when a tenant tries to delete a
// RoleBinding the system granted: to a trusted system service account, a service
// group, or a Project's own Project agent.
var ErrSystemManagedRoleBinding = errors.New("admin: role binding of a trusted system service account is managed by the system and cannot be deleted")

// systemManagedBindings returns the ids of the bindings the system granted: those
// whose principal is a registered trusted system service account, a service
// group (ADR-0098), or the Project's own Project agent (ADR-0132). Each kind costs one lookup for the whole list. A kind whose
// option was not given is not protected. A lookup error is returned rather than
// guessed at, so a delete fails closed.
func (s *Server) systemManagedBindings(ctx context.Context, bindings []repo.RoleBinding) (map[string]bool, error) {
	managed := make(map[string]bool)
	accounts, err := s.systemPrincipalIDs(bindings, rbac.PrincipalServiceAccount, func(ids []string) ([]string, error) {
		if s.trustedAccounts == nil {
			return nil, nil
		}
		return s.trustedAccounts.FilterRegistered(ctx, ids)
	})
	if err != nil {
		return nil, fmt.Errorf("admin: look up trusted system service accounts: %w", err)
	}
	groups, err := s.systemPrincipalIDs(bindings, rbac.PrincipalGroup, func(ids []string) ([]string, error) {
		if s.serviceGroups == nil {
			return nil, nil
		}
		return s.serviceGroups.FilterInProject(ctx, s.internalProjectID, ids)
	})
	if err != nil {
		return nil, fmt.Errorf("admin: look up service groups: %w", err)
	}
	for _, b := range bindings {
		switch b.Principal.Type {
		case rbac.PrincipalServiceAccount:
			managed[b.ID] = accounts[b.Principal.ID]
		case rbac.PrincipalGroup:
			managed[b.ID] = groups[b.Principal.ID]
		case rbac.PrincipalProjectAgent:
			// The grant Registry makes to the Project's own agent so the kubelet can
			// pull (ADR-0132); nothing recreates it once deleted. A share to another
			// Project's agent is the owner's to revoke, so it stays deletable.
			managed[b.ID] = b.Principal.ID == b.ProjectID
		}
	}
	return managed, nil
}

// systemPrincipalIDs collects the principal ids of the given type among bindings
// and returns those filter reports as system-owned.
func (s *Server) systemPrincipalIDs(bindings []repo.RoleBinding, principalType rbac.PrincipalType, filter func(ids []string) ([]string, error)) (map[string]bool, error) {
	var ids []string
	for _, b := range bindings {
		if b.Principal.Type == principalType {
			ids = append(ids, b.Principal.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	owned, err := filter(ids)
	if err != nil {
		return nil, err
	}
	set := make(map[string]bool, len(owned))
	for _, id := range owned {
		set[id] = true
	}
	return set, nil
}
