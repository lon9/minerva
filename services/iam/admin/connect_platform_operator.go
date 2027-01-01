package admin

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// platformOperators is the subset of *PlatformOperatorService
// PlatformServer's Operator management RPCs need (ADR-0023). Whether a
// caller is an Operator is not asked here: that is the caller's claim
// (ADR-0049).
type platformOperators interface {
	Grant(ctx context.Context, userID string) error
	Revoke(ctx context.Context, userID string) error
	List(ctx context.Context, pageSize int, pageToken string) ([]string, string, error)
}

// WhoAmI deliberately does not use requireOperator - Operator Console's
// login gate/UI display control needs to learn "you are not an operator"
// from the response itself (is_operator: false), not just get denied
// outright (ADR-0023).
func (s *PlatformServer) WhoAmI(ctx context.Context, req *iamv1.WhoAmIRequest) (*iamv1.WhoAmIResponse, error) {
	c, err := callerFromRequest(ctx)
	if err != nil {
		return nil, err
	}
	return &iamv1.WhoAmIResponse{UserId: c.Principal.ID, IsOperator: c.IsOperator}, nil
}

// GrantOperator requires the caller to already be an Operator (ADR-0023
// Decision 2: only existing Operators may appoint others).
//
// The event names the user even when the call is refused: someone who is not an
// Operator trying to appoint one is what the trail is for.
func (s *PlatformServer) GrantOperator(ctx context.Context, req *iamv1.GrantOperatorRequest) (_ *iamv1.GrantOperatorResponse, err error) {
	rec := s.platformScopeRecord(auditActionOperatorGrant, auditResourceOperator, req.GetUserId())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := s.operators.Grant(ctx, req.GetUserId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordOperatorGrantedEvent(ctx, req.GetUserId())
	return &iamv1.GrantOperatorResponse{}, nil
}

// RevokeOperator relies on PlatformOperatorService.Revoke to refuse leaving
// zero registered Operators (ErrLastPlatformOperator, mapped to
// CodeFailedPrecondition by connectError).
func (s *PlatformServer) RevokeOperator(ctx context.Context, req *iamv1.RevokeOperatorRequest) (_ *iamv1.RevokeOperatorResponse, err error) {
	rec := s.platformScopeRecord(auditActionOperatorRevoke, auditResourceOperator, req.GetUserId())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := s.operators.Revoke(ctx, req.GetUserId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordOperatorRevokedEvent(ctx, req.GetUserId())
	return &iamv1.RevokeOperatorResponse{}, nil
}

// ListOperators uses requireOperatorOrTrustedSystemService, not
// requireOperator like every other Operator-management RPC above: Operator
// Console (a human Operator) and notification-worker's OPERATOR-scope
// fan-out (design doc 4.3節, Notification Service Phase 4 - resolving every
// registered Operator's user_id, unfiltered) both need to reach it, the
// same "either" shape GetTrustedSystemServiceByName already established.
func (s *PlatformServer) ListOperators(ctx context.Context, req *iamv1.ListOperatorsRequest) (*iamv1.ListOperatorsResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	userIDs, nextPageToken, err := s.operators.List(ctx, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.ListOperatorsResponse{UserIds: userIDs, NextPageToken: nextPageToken}, nil
}
