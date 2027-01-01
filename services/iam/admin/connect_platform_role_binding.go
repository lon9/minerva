package admin

import (
	"context"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// platformRoleBindingCreator is the subset of *RoleBindingService
// GrantProjectAdminRole and GrantRoleToServiceGroup (Create) need. Reusing the
// same *RoleBindingService instance IamAdminService.Server's
// CreateRoleBinding/ListRoleBindings already use (wired in
// cmd/iam-admin/main.go) keeps L2 cache invalidation centralized in
// RoleBindingService.Create rather than writing role_bindings through a
// second, uninvalidated path.
type platformRoleBindingCreator interface {
	Create(ctx context.Context, binding rbac.RoleBinding) (string, error)
}

// GrantProjectAdminRole (ADR-0031): Project Service's only real use of a
// trusted RoleBinding create was always "grant the project creator IAM's
// 'strategos' basic role", which forced cmd/project-admin to carry that role's
// id as a deploy-time env var (PROJECT_ADMIN_ADMIN_ROLE_ID) since no RPC
// resolved it by name. This handler resolves it itself via
// catalog.GetRoleByName("strategos") - the same lookup SeedIAMPermissions
// already does - before delegating to roleBindings.Create, so the caller never
// needs to know the role's id at all. Guarded by requireTrustedSystemService
// (ADR-0025 Decision 3), not CheckPermission. The actual role resolution +
// binding creation is GrantAdminRoleBinding (grant_admin_role.go), shared with
// InternalProjectAdminService's bootstrap use (internal_project_admin.go).
//
// It is audited as the same resource and action as IamAdminService's
// CreateRoleBinding; the actor (a service account) is what tells a grant made by
// a trusted system service apart. The role's ID is in the event's metadata once
// it has been resolved: a refused call, or one whose lookup failed, records only
// the principal it was asked to make an admin.
func (s *PlatformServer) GrantProjectAdminRole(ctx context.Context, req *iamv1.GrantProjectAdminRoleRequest) (_ *iamv1.RoleBinding, err error) {
	principal := principalpb.FromProto(req.GetPrincipal())
	rec := auditRecord{
		action: auditActionRoleBindingCreate, resourceType: auditResourceRoleBinding, projectID: req.GetProjectId(),
		metadata: auditMetadata(map[string]any{
			"principal_type": principalTypeName(principal.Type),
			"principal_id":   truncateUTF8(principal.ID, maxAuditFieldBytes),
		}),
	}
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	id, roleID, grantErr := GrantAdminRoleBinding(ctx, s.catalog, s.roleBindings, req.GetProjectId(), principal)
	if roleID != "" {
		rec.metadata = roleBindingMetadata(principal, roleID)
	}
	if grantErr != nil {
		return nil, s.connectError(ctx, grantErr)
	}
	rec.resourceID = id
	return &iamv1.RoleBinding{
		RoleBindingId: id,
		ProjectId:     req.GetProjectId(),
		Principal:     principalpb.ToProto(principal),
		RoleId:        roleID,
	}, nil
}
