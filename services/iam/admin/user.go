package admin

import (
	"context"
	"uuid"

	"github.com/lon9/minerva/db/repo"
)

// defaultUserPageSize/maxUserPageSize follow AIP-158: an unspecified
// (proto3 default 0) or non-positive page_size falls back to a
// server-chosen default, and an oversized one is silently capped rather
// than rejected or served unbounded.
const (
	defaultUserPageSize = 50
	maxUserPageSize     = 200
)

// userReader is the subset of *repo.UserRepository UserService needs.
type userReader interface {
	GetByID(ctx context.Context, id string) (repo.User, error)
	List(ctx context.Context, pageSize int, pageToken string) ([]repo.User, string, error)
	GetByIDs(ctx context.Context, ids []string) ([]repo.User, error)
}

// UserService implements IAM Admin's read-only User RPCs
// (iam_admin.proto): GetUser, GetCurrentUser, and ListUsers. Users have no
// Create/Update/Delete here - they are only ever created by Phase 6's
// Google-login JIT-provisioning flow (design doc 3).
type UserService struct {
	users userReader
}

func NewUserService(users userReader) *UserService {
	return &UserService{users: users}
}

// GetUser returns the user identified by id. It backs both the GetUser RPC
// (id taken from the request) and the GetCurrentUser RPC (id resolved from
// the caller's verified JWT principal_id before reaching this layer) -
// both are the same lookup once an id is known, so there is no separate
// GetCurrentUser method here.
func (s *UserService) GetUser(ctx context.Context, id string) (repo.User, error) {
	return s.users.GetByID(ctx, id)
}

// ListUsers clamps pageSize into [1, maxUserPageSize] before delegating to
// the repository's keyset pagination.
func (s *UserService) ListUsers(ctx context.Context, pageSize int, pageToken string) ([]repo.User, string, error) {
	pageSize = clampPageSize(pageSize, defaultUserPageSize, maxUserPageSize)
	return s.users.List(ctx, pageSize, pageToken)
}

// ListUsersByIDs returns the users among ids that exist, ordered by id. An id
// with no matching user is skipped rather than an error, and so is one that is
// not a UUID: Organization Service holds principal ids as plain text, so one
// may outlive its user row or never have been a user id, and must not fail the
// whole listing (users.id is a uuid column).
func (s *UserService) ListUsersByIDs(ctx context.Context, ids []string) ([]repo.User, error) {
	usable := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, err := uuid.Parse(id); err == nil {
			usable = append(usable, id)
		}
	}
	if len(usable) == 0 {
		return nil, nil
	}
	return s.users.GetByIDs(ctx, usable)
}
