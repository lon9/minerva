package admin

import (
	"context"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// ListPermissions returns the full registered-permission catalog so the
// /iam/roles custom-role editor can build a picker grouped by service
// (web-console-design.md 8章). It intentionally does not paginate - see
// iam_admin.proto's comment on this RPC for why.
//
// RegisterPermission/RegisterPredefinedRole (the catalog's own mutating
// RPCs) moved to IamPlatformAdminService (connect_platform_catalog.go,
// ADR-0022) - IamAdminService keeps only this read-only RPC.
func (s *Server) ListPermissions(ctx context.Context, _ *iamv1.ListPermissionsRequest) (*iamv1.ListPermissionsResponse, error) {
	entries, err := s.permissions.List(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	permissions := make([]*iamv1.Permission, len(entries))
	for i, e := range entries {
		permissions[i] = &iamv1.Permission{Service: e.Service, PermissionKey: e.PermissionKey}
	}
	return &iamv1.ListPermissionsResponse{Permissions: permissions}, nil
}
