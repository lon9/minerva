package admin

import (
	"context"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// GetCurrentUser returns the caller's own User row. It never trusts a
// request field for the caller's identity - see callerPrincipalID.
func (s *Server) GetCurrentUser(ctx context.Context, req *iamv1.GetCurrentUserRequest) (*iamv1.User, error) {
	id, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	user, err := s.users.GetUser(ctx, id)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return userToProto(user), nil
}

// ListUsers returns the Users who are members of req.organization_id, and only
// them: a user outside the caller's Organization is never readable through
// IamAdminService (looking one up across Organizations is the Operator-only
// IamPlatformAdminService.ListAllUsers). The caller must itself be a member of
// the Organization. Membership comes from Organization Service, and any
// failure to confirm it denies (fail-closed).
func (s *Server) ListUsers(ctx context.Context, req *iamv1.ListUsersRequest) (*iamv1.ListUsersResponse, error) {
	callerID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	organizationID := req.GetOrganizationId()
	if organizationID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "organization_id is required")
	}
	if s.orgMembers == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ListUsers is unavailable: organization membership is not configured")
	}
	isMember, err := s.orgMembers.CheckMembership(ctx, organizationID, callerID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if !isMember {
		return nil, connect.NewError(connect.CodePermissionDenied, "caller is not a member of the organization")
	}
	memberIDs, nextPageToken, err := s.orgMembers.ListMemberPrincipalIDs(ctx, organizationID, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	users, err := s.users.ListUsersByIDs(ctx, memberIDs)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.ListUsersResponse{Users: usersToProto(users), NextPageToken: nextPageToken}, nil
}

func usersToProto(users []repo.User) []*iamv1.User {
	out := make([]*iamv1.User, len(users))
	for i, u := range users {
		out[i] = userToProto(u)
	}
	return out
}

func userToProto(u repo.User) *iamv1.User {
	return &iamv1.User{
		UserId:         u.ID,
		Email:          u.Email,
		CreateTime:     timestamppb.New(u.CreatedAt),
		DeactivateTime: deactivateTimeToProto(u.DeactivatedAt),
	}
}

func deactivateTimeToProto(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}
