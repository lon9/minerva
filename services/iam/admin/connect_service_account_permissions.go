package admin

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"

	"github.com/lon9/minerva/pkg/permcheck"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// ListServiceAccountPermissions returns what a ServiceAccount may do in a
// Project. It is limited to service accounts, and to who may read the
// Project's RoleBindings.
func (s *Server) ListServiceAccountPermissions(ctx context.Context, req *iamv1.ListServiceAccountPermissionsRequest) (*iamv1.ListServiceAccountPermissionsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRoleBindingRead); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(req.GetServiceAccountId())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "admin: service_account_id must be a UUID")
	}
	resp, err := s.authz.ListEffectivePermissions(ctx, &iamv1.ListEffectivePermissionsRequest{
		ProjectId: req.GetProjectId(),
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_SERVICE_ACCOUNT, PrincipalId: id.String()},
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "admin: list effective permissions failed", "error", err)
		return nil, s.connectError(ctx, errors.New("admin: list effective permissions failed"))
	}
	var refusal string
	if err := s.requireCallerHoldsServiceAccount(ctx, req.GetProjectId(), id.String(), "bind a workload to this service account"); err != nil {
		var connectErr *connect.Error
		// A check that could not be made is not a refusal.
		if errors.Is(err, permcheck.ErrCheckFailed) || !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
			return nil, err
		}
		refusal = connectErr.Message()
	}
	return &iamv1.ListServiceAccountPermissionsResponse{
		DelegationRefusal:             refusal,
		PermissionKeys:                resp.GetPermissionKeys(),
		ServiceDisabledPermissionKeys: resp.GetServiceDisabledPermissionKeys(),
	}, nil
}
