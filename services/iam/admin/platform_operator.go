package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/lon9/minerva/db/repo"
)

// ErrLastPlatformOperator is returned by PlatformOperatorService.Revoke when
// revoking userID would leave zero registered Platform Operators
// (ADR-0023 Risks: re-bootstrapping then requires a deploy-config change,
// IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL).
var ErrLastPlatformOperator = errors.New("admin: cannot revoke the last platform operator")

const (
	defaultPlatformOperatorPageSize = 50
	maxPlatformOperatorPageSize     = 200
)

// platformOperatorStore is the subset of *repo.PlatformOperatorRepository
// PlatformOperatorService needs.
type platformOperatorStore interface {
	IsOperator(ctx context.Context, userID string) (bool, error)
	Register(ctx context.Context, userID string) error
	Revoke(ctx context.Context, userID string) error
	Count(ctx context.Context) (int, error)
	List(ctx context.Context, pageSize int, pageToken string) ([]string, string, error)
}

// operatorGrantTargetStore is the subset of *UserService Grant needs to
// verify the target user_id actually exists before registering it as a
// Platform Operator (ADR-0023 task: "対象user_idの存在確認込み") -
// platformOperatorStore.Register itself is a blind idempotent INSERT and
// would otherwise silently accept any UUID, operator or not.
type operatorGrantTargetStore interface {
	GetUser(ctx context.Context, id string) (repo.User, error)
}

// PlatformOperatorService implements IamPlatformAdminService's Operator
// management RPCs (ADR-0023): Grant/Revoke/List, all guarded by the
// Operator claim (ADR-0049) via pkg/caller (an existing Operator must call
// them) rather than CheckPermission.
type PlatformOperatorService struct {
	operators platformOperatorStore
	users     operatorGrantTargetStore
}

// NewPlatformOperatorService wires a PlatformOperatorService.
func NewPlatformOperatorService(operators platformOperatorStore, users operatorGrantTargetStore) *PlatformOperatorService {
	return &PlatformOperatorService{operators: operators, users: users}
}

// Grant registers userID as a Platform Operator after confirming it names
// an actual user (ADR-0023 task 2) - Register itself would otherwise accept
// any UUID.
func (s *PlatformOperatorService) Grant(ctx context.Context, userID string) error {
	if _, err := s.users.GetUser(ctx, userID); err != nil {
		return err
	}
	if err := s.operators.Register(ctx, userID); err != nil {
		return err
	}
	return nil
}

// Revoke removes userID's Platform Operator membership, refusing to leave
// zero registered Operators (ADR-0023 Risks). Revoking a userID that is
// already not an Operator is a no-op success and skips the count check
// entirely - it can never bring the count to zero, so it must still succeed
// even when the caller happens to be the sole remaining Operator revoking
// someone else. The IsOperator check, the Count check, and the Revoke are
// not run in one transaction - Phase1 has no expectation of concurrent
// Operator-roster edits, and a lost race here would at worst allow a
// temporary drop to zero, not silent data corruption.
func (s *PlatformOperatorService) Revoke(ctx context.Context, userID string) error {
	isOperator, err := s.operators.IsOperator(ctx, userID)
	if err != nil {
		return err
	}
	if !isOperator {
		return nil
	}
	count, err := s.operators.Count(ctx)
	if err != nil {
		return err
	}
	if count <= 1 {
		return fmt.Errorf("%w: %s", ErrLastPlatformOperator, userID)
	}
	if err := s.operators.Revoke(ctx, userID); err != nil {
		return err
	}
	return nil
}

// List clamps pageSize into [1, maxPlatformOperatorPageSize] before
// delegating to the repository's keyset pagination.
func (s *PlatformOperatorService) List(ctx context.Context, pageSize int, pageToken string) ([]string, string, error) {
	pageSize = clampPageSize(pageSize, defaultPlatformOperatorPageSize, maxPlatformOperatorPageSize)
	return s.operators.List(ctx, pageSize, pageToken)
}
