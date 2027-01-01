package admin

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// GrantRoleToProjectAgent binds roleName on projectID to that Project's own
// Project agent (project-agent:<project_id>, ADR-0132). It is the counterpart of
// GrantRoleToServiceGroup for a grantee that is derived rather than stored:
// neither the grantee nor the target Project comes from anywhere but project_id,
// so a service cannot grant a Project's agent a role on another Project, and the
// role must be one the calling service declared grantable. Sharing images with
// another Project's agent is an ordinary RoleBinding made by that Project's owner.
//
// Audited as a role binding creation; a refused call is recorded too.
func (s *PlatformServer) GrantRoleToProjectAgent(ctx context.Context, req *iamv1.GrantRoleToProjectAgentRequest) (_ *iamv1.RoleBinding, err error) {
	projectID, roleName := req.GetProjectId(), req.GetRoleName()
	grantee := rbac.Principal{Type: rbac.PrincipalProjectAgent, ID: projectID}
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
		return nil, connect.NewError(connect.CodeInvalidArgument, "admin: grant role to project agent: project_id and role_name must not be empty")
	}
	_, role, err := s.resolveGrantableRole(ctx, caller, roleName)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}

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
