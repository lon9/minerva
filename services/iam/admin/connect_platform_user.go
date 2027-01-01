package admin

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// platformUsers is the subset of *UserService ListAllUsers needs.
type platformUsers interface {
	ListUsers(ctx context.Context, pageSize int, pageToken string) ([]repo.User, string, error)
	GetUser(ctx context.Context, id string) (repo.User, error)
}

// ListAllUsers returns every User regardless of Organization, for Operator
// Console (e.g. picking the target of GrantOperator). Operator-only: the
// tenant-facing IamAdminService.ListUsers is scoped to one Organization's members.
func (s *PlatformServer) ListAllUsers(ctx context.Context, req *iamv1.ListAllUsersRequest) (*iamv1.ListUsersResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.users == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ListAllUsers is unavailable: users are not configured")
	}
	users, nextPageToken, err := s.users.ListUsers(ctx, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.ListUsersResponse{Users: usersToProto(users), NextPageToken: nextPageToken}, nil
}

// platformUserDeactivator is the subset of *repo.UserRepository the
// deactivation RPCs need.
type platformUserDeactivator interface {
	SetDeactivated(ctx context.Context, id string, deactivated bool) error
}

// hydraSessionRevoker ends a user's Hydra consent and login sessions, with the
// refresh tokens issued under them.
type hydraSessionRevoker interface {
	RevokeUserSessions(ctx context.Context, subject string) error
}

// DeactivateUser stops a user's access (ADR-0139). The flag is set first, so
// from then on no new token is issued and IAM Authz denies the user; the Hydra
// sessions and refresh tokens are revoked after, so a 24 hour refresh token
// cannot bring them back. If the revocation fails the call fails with
// Unavailable although the user is already deactivated; both steps are
// idempotent, so the Operator retries. An Operator cannot deactivate themselves.
func (s *PlatformServer) DeactivateUser(ctx context.Context, req *iamv1.DeactivateUserRequest) (_ *iamv1.DeactivateUserResponse, err error) {
	rec := s.platformScopeRecord(auditActionUserDeactivate, auditResourceUser, req.GetUserId())
	defer s.settleAudit(ctx, &rec, &err)
	caller, err := s.requireOperator(ctx)
	if err != nil {
		return nil, err
	}
	userID := req.GetUserId()
	if err := s.requireDeactivation(userID); err != nil {
		return nil, err
	}
	if userID == caller.ID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "an Operator cannot deactivate themselves")
	}
	if err := s.userDeactivator.SetDeactivated(ctx, userID, true); err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.sessionRevoker.RevokeUserSessions(ctx, userID); err != nil {
		s.logger.ErrorContext(ctx, "iam: revoke hydra sessions of a deactivated user", "user_id", userID, "error", err)
		return nil, connect.NewError(connect.CodeUnavailable, "the user is deactivated but revoking their sessions failed; retry")
	}
	return &iamv1.DeactivateUserResponse{}, nil
}

// ReactivateUser lets a deactivated user log in again. Sessions revoked at
// deactivation do not come back.
func (s *PlatformServer) ReactivateUser(ctx context.Context, req *iamv1.ReactivateUserRequest) (_ *iamv1.ReactivateUserResponse, err error) {
	rec := s.platformScopeRecord(auditActionUserReactivate, auditResourceUser, req.GetUserId())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := s.requireDeactivation(req.GetUserId()); err != nil {
		return nil, err
	}
	if err := s.userDeactivator.SetDeactivated(ctx, req.GetUserId(), false); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.ReactivateUserResponse{}, nil
}

func (s *PlatformServer) requireDeactivation(userID string) error {
	if s.userDeactivator == nil || s.sessionRevoker == nil {
		return connect.NewError(connect.CodeUnimplemented, "user deactivation is unavailable: it is not configured")
	}
	if userID == "" {
		return connect.NewError(connect.CodeInvalidArgument, "user_id is required")
	}
	return nil
}

// CheckUser reports whether principal_id belongs to a User. Organization
// Service calls it before adding an owner; only a trusted system service may.
func (s *PlatformServer) CheckUser(ctx context.Context, req *iamv1.CheckUserRequest) (*iamv1.CheckUserResponse, error) {
	if _, err := s.requireTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if s.users == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "looking up a user is unavailable: it is not configured")
	}
	id := req.GetPrincipalId()
	if id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "principal_id is required")
	}
	// The column is a uuid: an id of another shape belongs to no user.
	if _, err := uuid.Parse(id); err != nil {
		return &iamv1.CheckUserResponse{}, nil
	}
	_, err := s.users.GetUser(ctx, id)
	if errors.Is(err, repo.ErrNotFound) {
		return &iamv1.CheckUserResponse{}, nil
	}
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.CheckUserResponse{IsUser: true}, nil
}
