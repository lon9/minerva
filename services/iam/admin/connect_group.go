package admin

import (
	"context"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

func (s *Server) CreateGroup(ctx context.Context, req *iamv1.CreateGroupRequest) (_ *iamv1.Group, err error) {
	rec := auditRecord{action: auditActionGroupCreate, resourceType: auditResourceGroup, projectID: req.GetProjectId(), metadata: nameMetadata(req.GetName())}
	defer s.settleAudit(ctx, &rec, &err)
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionGroupCreate); err != nil {
		return nil, err
	}
	group, err := s.groups.Create(ctx, req.GetProjectId(), req.GetName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = group.ID
	return groupToProto(group), nil
}

func (s *Server) GetGroup(ctx context.Context, req *iamv1.GetGroupRequest) (*iamv1.Group, error) {
	group, err := s.groups.Get(ctx, req.GetGroupId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.requirePermission(ctx, group.ProjectID, PermissionGroupRead); err != nil {
		return nil, err
	}
	return groupToProto(group), nil
}

func (s *Server) ListGroups(ctx context.Context, req *iamv1.ListGroupsRequest) (*iamv1.ListGroupsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionGroupRead); err != nil {
		return nil, err
	}
	groups, nextPageToken, err := s.groups.List(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoGroups := make([]*iamv1.Group, len(groups))
	for i, g := range groups {
		protoGroups[i] = groupToProto(g)
	}
	return &iamv1.ListGroupsResponse{Groups: protoGroups, NextPageToken: nextPageToken}, nil
}

func (s *Server) DeleteGroup(ctx context.Context, req *iamv1.DeleteGroupRequest) (_ *iamv1.DeleteGroupResponse, err error) {
	rec := auditRecord{action: auditActionGroupDelete, resourceType: auditResourceGroup}
	defer s.settleAudit(ctx, &rec, &err)
	group, err := s.requireGroupPermission(ctx, req.GetGroupId(), PermissionGroupDelete, &rec)
	rec.metadata = nameMetadata(group.Name) // the name of what was deleted, even when the call is refused
	if err != nil {
		return nil, err
	}
	if err := s.groups.Delete(ctx, req.GetGroupId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.DeleteGroupResponse{}, nil
}

func (s *Server) AddGroupMember(ctx context.Context, req *iamv1.AddGroupMemberRequest) (_ *iamv1.AddGroupMemberResponse, err error) {
	member := principalpb.FromProto(req.GetMember())
	rec := auditRecord{action: auditActionGroupMemberAdd, resourceType: auditResourceGroup, metadata: memberMetadata(member)}
	defer s.settleAudit(ctx, &rec, &err)
	group, err := s.requireGroupPermission(ctx, req.GetGroupId(), PermissionGroupMemberCreate, &rec)
	if err != nil {
		return nil, err
	}
	if err := s.requireCallerMayJoinGroupMember(ctx, group.ProjectID, group.ID); err != nil {
		return nil, err
	}
	if err := s.groupMembers.AddMember(ctx, req.GetGroupId(), member); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.AddGroupMemberResponse{}, nil
}

func (s *Server) RemoveGroupMember(ctx context.Context, req *iamv1.RemoveGroupMemberRequest) (_ *iamv1.RemoveGroupMemberResponse, err error) {
	member := principalpb.FromProto(req.GetMember())
	rec := auditRecord{action: auditActionGroupMemberRemove, resourceType: auditResourceGroup, metadata: memberMetadata(member)}
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireGroupPermission(ctx, req.GetGroupId(), PermissionGroupMemberDelete, &rec); err != nil {
		return nil, err
	}
	if err := s.groupMembers.RemoveMember(ctx, req.GetGroupId(), member); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.RemoveGroupMemberResponse{}, nil
}

// requireGroupPermission resolves groupID's owning project via the existing Get
// lookup and authorizes the call against it. It returns the group it found,
// even when the permission check then refuses (the zero group when there was
// none), and fills in rec's project and resource ID, so that a refusal or a
// failure after this point is still recorded against the right project.
func (s *Server) requireGroupPermission(ctx context.Context, groupID, permissionKey string, rec *auditRecord) (repo.Group, error) {
	group, err := s.groups.Get(ctx, groupID)
	if err != nil {
		return repo.Group{}, s.connectError(ctx, err)
	}
	rec.projectID, rec.resourceID = group.ProjectID, group.ID
	return group, s.requirePermission(ctx, group.ProjectID, permissionKey)
}

func (s *Server) ListGroupMembers(ctx context.Context, req *iamv1.ListGroupMembersRequest) (*iamv1.ListGroupMembersResponse, error) {
	group, err := s.groups.Get(ctx, req.GetGroupId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.requirePermission(ctx, group.ProjectID, PermissionGroupRead); err != nil {
		return nil, err
	}
	members, nextPageToken, err := s.groupMembers.ListMembers(ctx, req.GetGroupId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoMembers := make([]*iamv1.Principal, len(members))
	for i, m := range members {
		protoMembers[i] = principalpb.ToProto(m)
	}
	return &iamv1.ListGroupMembersResponse{Members: protoMembers, NextPageToken: nextPageToken}, nil
}

func groupToProto(g repo.Group) *iamv1.Group {
	return &iamv1.Group{
		GroupId:   g.ID,
		ProjectId: g.ProjectID,
		Name:      g.Name,
	}
}
