package authz

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// checker is the subset of *Service the gRPC adapter needs: domain-typed
// CheckPermission/CheckPermissions/ListEffectivePermissions, decoupled from
// proto so unit tests can substitute a fake instead of standing up
// Postgres/Valkey.
type checker interface {
	CheckPermissionDecision(ctx context.Context, projectID string, principal rbac.Principal, permissionKey string) (Decision, error)
	CheckPermissions(ctx context.Context, projectID string, principal rbac.Principal, permissionKeys []string) (map[string]bool, error)
	CheckPermissionForPrincipals(ctx context.Context, projectID string, principals []rbac.Principal, permissionKey string) (map[string]bool, error)
	ListEffectivePermissions(ctx context.Context, projectID string, principal rbac.Principal) (granted, serviceDisabled []string, err error)
	ClientRevoked(ctx context.Context, principal rbac.Principal, clientID string) (bool, error)
}

// GRPCServer implements iamv1.IamAuthzServiceServer by translating proto
// requests/responses to/from Service's domain-typed methods (design doc 2,
// 6: the wire contract other services and pkg/authz depend on).
type GRPCServer struct {
	iamv1.UnimplementedIamAuthzServiceServer
	svc checker
}

// NewGRPCServer builds the gRPC front for an authz checker (typically
// *Service, wired with its Postgres/Valkey dependencies by cmd/iam-authz).
func NewGRPCServer(svc checker) *GRPCServer {
	return &GRPCServer{svc: svc}
}

func (s *GRPCServer) CheckPermission(ctx context.Context, req *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
	principal := principalpb.FromProto(req.GetPrincipal())
	revoked, err := s.svc.ClientRevoked(ctx, principal, req.GetClientId())
	if err != nil {
		return nil, grpcCheckError("check permission", err)
	}
	if revoked {
		return &iamv1.CheckPermissionResponse{DenyReason: denyReasonToProto(DenyReasonPermissionDenied)}, nil
	}
	decision, err := s.svc.CheckPermissionDecision(ctx, req.GetProjectId(), principal, req.GetPermissionKey())
	if err != nil {
		return nil, grpcCheckError("check permission", err)
	}
	return &iamv1.CheckPermissionResponse{Allowed: decision.Allowed, DenyReason: denyReasonToProto(decision.Reason), ServiceId: decision.ServiceID}, nil
}

// grpcCheckError wraps a failed check. An unknown permission_key answers
// InvalidArgument; everything else stays a server error.
func grpcCheckError(op string, err error) error {
	if errors.Is(err, rbac.ErrUnknownPermissionKey) {
		return status.Errorf(codes.InvalidArgument, "authz: %s: %v", op, err)
	}
	return fmt.Errorf("authz: %s: %w", op, err)
}

func denyReasonToProto(r DenyReason) iamv1.DenyReason {
	switch r {
	case DenyReasonPermissionDenied:
		return iamv1.DenyReason_DENY_REASON_PERMISSION_DENIED
	case DenyReasonServiceNotEnabled:
		return iamv1.DenyReason_DENY_REASON_SERVICE_NOT_ENABLED
	default:
		return iamv1.DenyReason_DENY_REASON_UNSPECIFIED
	}
}

func (s *GRPCServer) CheckPermissions(ctx context.Context, req *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
	allowed, err := s.svc.CheckPermissions(ctx, req.GetProjectId(), principalpb.FromProto(req.GetPrincipal()), req.GetPermissionKeys())
	if err != nil {
		return nil, grpcCheckError("check permissions", err)
	}
	return &iamv1.CheckPermissionsResponse{Allowed: allowed}, nil
}

func (s *GRPCServer) CheckPermissionForPrincipals(ctx context.Context, req *iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
	principals := make([]rbac.Principal, len(req.GetPrincipals()))
	for i, p := range req.GetPrincipals() {
		principals[i] = principalpb.FromProto(p)
	}
	allowed, err := s.svc.CheckPermissionForPrincipals(ctx, req.GetProjectId(), principals, req.GetPermissionKey())
	if err != nil {
		return nil, grpcCheckError("check permission for principals", err)
	}
	return &iamv1.CheckPermissionForPrincipalsResponse{Allowed: allowed}, nil
}

func (s *GRPCServer) ListEffectivePermissions(ctx context.Context, req *iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error) {
	keys, disabled, err := s.svc.ListEffectivePermissions(ctx, req.GetProjectId(), principalpb.FromProto(req.GetPrincipal()))
	if err != nil {
		return nil, fmt.Errorf("authz: list effective permissions: %w", err)
	}
	return &iamv1.ListEffectivePermissionsResponse{PermissionKeys: keys, ServiceDisabledPermissionKeys: disabled}, nil
}
