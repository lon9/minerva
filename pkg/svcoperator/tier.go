// Package svcoperator holds helpers shared by the services' ServiceOperatorService
// implementations (ADR-0029/0030).
package svcoperator

import (
	"github.com/lon9/minerva/pkg/rbac"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
)

// TierToProto maps an rbac.Tier to its ServiceOperatorService wire form. An
// unknown tier maps to ADMIN, the most restrictive tier.
func TierToProto(t rbac.Tier) serviceoperatorv1.PermissionTier {
	switch t {
	case rbac.TierReader:
		return serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER
	case rbac.TierWriter:
		return serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER
	default:
		return serviceoperatorv1.PermissionTier_PERMISSION_TIER_ADMIN
	}
}

// ProjectDeletedResponse builds the OnProjectDeleted reply from a service's
// deletion pass: an error is reported as STATUS_FAILED (so Project Service
// retries), anything left over as STATUS_IN_PROGRESS, otherwise STATUS_DONE.
func ProjectDeletedResponse(remaining int, err error) *serviceoperatorv1.OnProjectDeletedResponse {
	if err != nil {
		return &serviceoperatorv1.OnProjectDeletedResponse{
			Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED, Reason: err.Error(),
		}
	}
	if remaining > 0 {
		return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_IN_PROGRESS}
	}
	return &serviceoperatorv1.OnProjectDeletedResponse{Status: serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE}
}
