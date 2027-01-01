package admin

import (
	"context"
	"fmt"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/fieldmask"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func (s *Server) CreateCustomRole(ctx context.Context, req *iamv1.CreateCustomRoleRequest) (_ *iamv1.Role, err error) {
	rec := auditRecord{
		action: auditActionRoleCreate, resourceType: auditResourceRole, projectID: req.GetProjectId(),
		metadata: permissionKeysMetadata(req.GetName(), req.GetPermissionKeys()),
	}
	defer s.settleAudit(ctx, &rec, &err)
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRoleCreate); err != nil {
		return nil, err
	}
	if err := s.requireCallerMayGrantKeys(ctx, req.GetProjectId(), req.GetPermissionKeys()); err != nil {
		return nil, err
	}
	if err := managedlabel.Validate(req.GetLabels()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	role, err := s.roles.Create(ctx, req.GetProjectId(), req.GetName(), req.GetPermissionKeys(), req.GetLabels())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// The role exists now: recorded here, so that failing to build the response
	// below is not read as the create having failed.
	rec.resourceID = role.ID
	s.recordAudit(ctx, &rec, nil)
	return s.roleResponse(ctx, role)
}

// customRoleUpdatable are the Role fields an update_mask may name; everything
// else on a Role (type, project, id, create_time) is not changeable.
var customRoleUpdatable = map[string]bool{"name": true, "permission_keys": true}

// UpdateCustomRole changes the fields named in update_mask: "name" and/or
// "permission_keys" (the new complete set). A field the mask does not name keeps
// its current value.
func (s *Server) UpdateCustomRole(ctx context.Context, req *iamv1.UpdateCustomRoleRequest) (_ *iamv1.Role, err error) {
	// A refused attempt is recorded with what was asked for; an accepted one is
	// re-recorded below with the values that are actually applied.
	rec := auditRecord{
		action: auditActionRoleUpdate, resourceType: auditResourceRole,
		metadata: permissionKeysMetadata(req.GetResource().GetName(), req.GetResource().GetPermissionKeys()),
	}
	defer s.settleAudit(ctx, &rec, &err)
	current, err := s.requireRolePermission(ctx, req.GetRoleId(), PermissionRoleUpdate, &rec)
	if err != nil {
		return nil, err
	}
	resource := req.GetResource()
	if resource == nil {
		resource = &iamv1.Role{}
	}
	paths, err := fieldmask.Resolve(resource, req.GetUpdateMask())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	name, keys := current.Name, roleToProto(current, catalog).GetPermissionKeys()
	for _, path := range paths {
		switch {
		case !customRoleUpdatable[path]:
			return nil, s.connectError(ctx, fmt.Errorf("%w: only \"name\" and \"permission_keys\" can be updated, got %q", fieldmask.ErrInvalidMask, path))
		case path == "name":
			name = resource.GetName()
		case path == "permission_keys":
			keys = resource.GetPermissionKeys()
		}
	}
	rec.metadata = permissionKeysMetadata(name, keys)
	// Checked here as well as in the service: the escalation check below reads
	// current, so current must be what the caller's etag describes.
	if err := etag.Check(RoleETag(current), resource.GetEtag()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.requireCallerMayAddPermissions(ctx, current, keys); err != nil {
		return nil, err
	}
	role, err := s.roles.Update(ctx, req.GetRoleId(), name, keys, resource.GetEtag())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordAudit(ctx, &rec, nil)
	return s.roleResponse(ctx, role)
}

func (s *Server) DeleteCustomRole(ctx context.Context, req *iamv1.DeleteCustomRoleRequest) (_ *iamv1.DeleteCustomRoleResponse, err error) {
	rec := auditRecord{action: auditActionRoleDelete, resourceType: auditResourceRole}
	defer s.settleAudit(ctx, &rec, &err)
	role, err := s.requireRolePermission(ctx, req.GetRoleId(), PermissionRoleDelete, &rec)
	rec.metadata = nameMetadata(role.Name) // the name of what was deleted, even when the call is refused
	if err != nil {
		return nil, err
	}
	if err := s.roles.Delete(ctx, req.GetRoleId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.DeleteCustomRoleResponse{}, nil
}

// requireRolePermission resolves roleID's owning project (via the existing
// GetRole lookup - a custom role always has a non-nil ProjectID, design doc
// 4) and authorizes the call against it. A basic/predefined role has a nil
// ProjectID; requirePermission is skipped for those since UpdateCustomRole/
// DeleteCustomRole already reject non-custom roles with ErrRoleNotCustom at
// the service layer regardless of authorization outcome.
//
// It returns the role it found, even when the permission check then refuses
// (the zero role when there was none), and fills in rec's project and resource
// ID, so that a refusal or a failure afterwards is recorded against the right
// project. A basic/predefined role has no project, so calls on one are not
// recorded: they belong to no tenant.
func (s *Server) requireRolePermission(ctx context.Context, roleID, permissionKey string, rec *auditRecord) (repo.Role, error) {
	role, err := s.roles.Get(ctx, roleID)
	if err != nil {
		return repo.Role{}, s.connectError(ctx, err)
	}
	if role.ProjectID == nil {
		return role, nil
	}
	rec.projectID, rec.resourceID = *role.ProjectID, role.ID
	return role, s.requirePermission(ctx, *role.ProjectID, permissionKey)
}

func (s *Server) GetRole(ctx context.Context, req *iamv1.GetRoleRequest) (*iamv1.Role, error) {
	role, err := s.roles.Get(ctx, req.GetRoleId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if role.ProjectID != nil {
		if err := s.requirePermission(ctx, *role.ProjectID, PermissionRoleRead); err != nil {
			return nil, err
		}
	}
	return s.roleResponse(ctx, role)
}

// ListRoles only gates a project's own custom roles: an empty ProjectId
// returns just the global basic/predefined roles (db/repo's RoleRepository.
// List doc comment) ungated, since they carry no Tenant Project data. A
// project-scoped call that fails PermissionRoleRead degrades to that same
// global-only listing instead of denying outright - most commonly, nobody
// has any permission at all yet because IAM's permission catalog has never
// been seeded (every basic role's permission set is empty until then), and
// a caller must still be able to see that the "strategos" role exists in order
// to be granted it. Only the project's own custom roles - which do carry
// Tenant Project data - stay behind the permission check.
func (s *Server) ListRoles(ctx context.Context, req *iamv1.ListRolesRequest) (*iamv1.ListRolesResponse, error) {
	projectID := req.GetProjectId()
	if projectID != "" {
		if err := s.requirePermission(ctx, projectID, PermissionRoleRead); err != nil {
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				return nil, err
			}
			projectID = ""
		}
	}
	roles, nextPageToken, err := s.roles.List(ctx, projectID, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoRoles := make([]*iamv1.Role, len(roles))
	for i, r := range roles {
		protoRoles[i] = roleToProto(r, catalog)
	}
	return &iamv1.ListRolesResponse{Roles: protoRoles, NextPageToken: nextPageToken}, nil
}

// roleResponse loads the current permission catalog and converts role,
// shared by every single-Role RPC: permission_bitmask never crosses this
// boundary (design doc 9), so every response needs a fresh catalog lookup
// to translate it back into permission_keys.
func (s *Server) roleResponse(ctx context.Context, role repo.Role) (*iamv1.Role, error) {
	catalog, err := s.loadCatalog(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return roleToProto(role, catalog), nil
}

func (s *Server) loadCatalog(ctx context.Context) (rbac.Catalog, error) {
	entries, err := s.permissions.List(ctx)
	if err != nil {
		return rbac.Catalog{}, err
	}
	return rbac.NewCatalog(entries)
}

func roleToProto(r repo.Role, catalog rbac.Catalog) *iamv1.Role {
	var projectID string
	if r.ProjectID != nil {
		projectID = *r.ProjectID
	}
	return &iamv1.Role{
		RoleId:         r.ID,
		Type:           roleTypeToProto(r.Type),
		ProjectId:      projectID,
		Name:           r.Name,
		PermissionKeys: catalog.Keys(r.Permissions),
		Etag:           RoleETag(r),
		Labels:         r.Labels,
	}
}

func roleTypeToProto(t string) iamv1.RoleType {
	switch t {
	case "basic":
		return iamv1.RoleType_ROLE_TYPE_BASIC
	case "predefined":
		return iamv1.RoleType_ROLE_TYPE_PREDEFINED
	case "custom":
		return iamv1.RoleType_ROLE_TYPE_CUSTOM
	default:
		return iamv1.RoleType_ROLE_TYPE_UNSPECIFIED
	}
}
