package svcoperator

import (
	"context"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/rbac"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// DescribeCatalog is the body of every service's DescribeCatalog RPC. Only IAM
// (as a trusted system service) or an Operator may call it. roles may be nil for
// a service with no predefined roles.
func DescribeCatalog(ctx context.Context, perms []rbac.PermissionSpec, roles []rbac.PredefinedRoleSpec, lifecycle *serviceoperatorv1.ServiceLifecycleSpec) (*serviceoperatorv1.DescribeCatalogResponse, error) {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := c.RequireOperatorOrTrustedSystemService(); err != nil {
		return nil, err
	}
	resp := &serviceoperatorv1.DescribeCatalogResponse{Lifecycle: lifecycle}
	resp.Permissions = make([]*serviceoperatorv1.PermissionSpec, len(perms))
	for i, spec := range perms {
		resp.Permissions[i] = &serviceoperatorv1.PermissionSpec{Key: spec.Key, Tier: TierToProto(spec.Tier)}
	}
	if len(roles) > 0 {
		resp.PredefinedRoles = make([]*serviceoperatorv1.PredefinedRoleSpec, len(roles))
		for i, role := range roles {
			resp.PredefinedRoles[i] = &serviceoperatorv1.PredefinedRoleSpec{Name: role.Name, PermissionKeys: role.PermissionKeys}
		}
	}
	return resp, nil
}
