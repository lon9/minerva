package nodeagent

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/observability"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// backendClient is the subset of iamv1.IamAuthzServiceClient Server needs to
// forward an L1 miss to the real IAM Authz (design doc 6.3 step 4). The
// generated gRPC client satisfies this automatically; tests substitute a
// fake.
type backendClient interface {
	CheckPermission(ctx context.Context, in *iamv1.CheckPermissionRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionResponse, error)
	CheckPermissions(ctx context.Context, in *iamv1.CheckPermissionsRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionsResponse, error)
	CheckPermissionForPrincipals(ctx context.Context, in *iamv1.CheckPermissionForPrincipalsRequest, opts ...grpc.CallOption) (*iamv1.CheckPermissionForPrincipalsResponse, error)
	ListEffectivePermissions(ctx context.Context, in *iamv1.ListEffectivePermissionsRequest, opts ...grpc.CallOption) (*iamv1.ListEffectivePermissionsResponse, error)
}

// Server implements IamAuthzServiceServer (design doc 6, Phase 7 item 1):
// the same gRPC interface as IAM Authz itself, fronted by an L1 in-memory
// cache and forwarding misses to backend. It is exposed over a Unix Domain
// Socket by the Node Agent's entrypoint (design doc 6.4); Server itself is
// transport-agnostic.
type Server struct {
	iamv1.UnimplementedIamAuthzServiceServer
	backend backendClient
	cache   *Cache
}

// NewServer builds a Node Agent gRPC server that answers from cache when
// possible and forwards to backend (the real IAM Authz) on a miss.
func NewServer(backend backendClient, cache *Cache) *Server {
	return &Server{backend: backend, cache: cache}
}

// CheckPermission answers from L1 when possible; on a miss it forwards to
// backend and caches the result (design doc 6.3 steps 3-4). An L1 hit
// records minerva.authz.check.duration tagged tier=l1 (design doc 8章); a
// miss does not record here - backend (the real IAM Authz) records its own
// l2/l3 sample for the forwarded request, so recording again here would
// double count the same check.
func (s *Server) CheckPermission(ctx context.Context, req *iamv1.CheckPermissionRequest) (*iamv1.CheckPermissionResponse, error) {
	start := time.Now()
	key := cacheKeyFromRequest(req.ProjectId, req.Principal, req.PermissionKey)
	// A removed client's denial must not answer for the user, nor the reverse.
	key.ClientID = req.ClientId
	// A denial cached without a reason came from a batch call, which returns
	// only bool; it is forwarded rather than answered, so "service not enabled"
	// (ADR-0100) is never reported as a plain permission denial.
	if allowed, reason, serviceID, ok := s.cache.GetDecision(key); ok && (allowed || reason != iamv1.DenyReason_DENY_REASON_UNSPECIFIED) {
		observability.RecordAuthzCheckDuration(ctx, observability.TierL1, allowed, time.Since(start))
		return &iamv1.CheckPermissionResponse{Allowed: allowed, DenyReason: reason, ServiceId: serviceID}, nil
	}

	resp, err := s.backend.CheckPermission(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("nodeagent: forward CheckPermission: %w", err)
	}

	reason := resp.DenyReason
	if !resp.Allowed && reason == iamv1.DenyReason_DENY_REASON_UNSPECIFIED {
		// A backend that denies without naming a reason is a plain denial;
		// caching it as such keeps repeated denied checks served from L1.
		reason = iamv1.DenyReason_DENY_REASON_PERMISSION_DENIED
	}
	s.cache.SetDecision(key, resp.Allowed, reason, resp.ServiceId)
	return resp, nil
}

// CheckPermissions answers cached permission_keys from L1 and forwards only
// the missing ones to backend in a single batched call (design doc 6.3 step
// 3: "ミスしたpermission_keyだけをまとめてIAM Authzへ転送する"). Each L1
// hit records its own minerva.authz.check.duration tier=l1 sample (design
// doc 8章), same double-counting rationale as CheckPermission.
func (s *Server) CheckPermissions(ctx context.Context, req *iamv1.CheckPermissionsRequest) (*iamv1.CheckPermissionsResponse, error) {
	allowed := make(map[string]bool, len(req.PermissionKeys))
	var missingKeys []string

	for _, permissionKey := range req.PermissionKeys {
		hitStart := time.Now()
		key := cacheKeyFromRequest(req.ProjectId, req.Principal, permissionKey)
		if v, ok := s.cache.Get(key); ok {
			allowed[permissionKey] = v
			observability.RecordAuthzCheckDuration(ctx, observability.TierL1, v, time.Since(hitStart))
			continue
		}
		missingKeys = append(missingKeys, permissionKey)
	}

	if len(missingKeys) == 0 {
		return &iamv1.CheckPermissionsResponse{Allowed: allowed}, nil
	}

	resp, err := s.backend.CheckPermissions(ctx, &iamv1.CheckPermissionsRequest{
		ProjectId:      req.ProjectId,
		Principal:      req.Principal,
		PermissionKeys: missingKeys,
	})
	if err != nil {
		return nil, fmt.Errorf("nodeagent: forward CheckPermissions: %w", err)
	}

	for permissionKey, v := range resp.Allowed {
		allowed[permissionKey] = v
		s.cache.Set(cacheKeyFromRequest(req.ProjectId, req.Principal, permissionKey), v)
	}

	return &iamv1.CheckPermissionsResponse{Allowed: allowed}, nil
}

// CheckPermissionForPrincipals is CheckPermissions' counterpart on the
// opposite axis (design doc 6.3 step 3, extended by the 2026-09-26 fan-out
// N+1 fix): it answers cached principals from L1 and forwards only the
// principals still missing a cached decision for this project_id/
// permission_key to backend in a single batched call, then caches each
// forwarded principal's resolved decision individually - so a later
// CheckPermission/CheckPermissions call against the same
// (project_id, principal, permission_key) can still hit L1.
func (s *Server) CheckPermissionForPrincipals(ctx context.Context, req *iamv1.CheckPermissionForPrincipalsRequest) (*iamv1.CheckPermissionForPrincipalsResponse, error) {
	allowed := make(map[string]bool, len(req.Principals))
	var missing []*iamv1.Principal

	for _, principal := range req.Principals {
		hitStart := time.Now()
		key := cacheKeyFromRequest(req.ProjectId, principal, req.PermissionKey)
		if v, ok := s.cache.Get(key); ok {
			allowed[principal.GetPrincipalId()] = v
			observability.RecordAuthzCheckDuration(ctx, observability.TierL1, v, time.Since(hitStart))
			continue
		}
		missing = append(missing, principal)
	}

	if len(missing) == 0 {
		return &iamv1.CheckPermissionForPrincipalsResponse{Allowed: allowed}, nil
	}

	resp, err := s.backend.CheckPermissionForPrincipals(ctx, &iamv1.CheckPermissionForPrincipalsRequest{
		ProjectId:     req.ProjectId,
		Principals:    missing,
		PermissionKey: req.PermissionKey,
	})
	if err != nil {
		return nil, fmt.Errorf("nodeagent: forward CheckPermissionForPrincipals: %w", err)
	}

	// Driven off resp.Allowed (like CheckPermissions' equivalent loop below),
	// not off missing: if a backend response ever omitted an entry for a
	// requested principal, this omits it from the result too rather than
	// fabricating and caching a false "denied" decision for it.
	missingByID := make(map[string]*iamv1.Principal, len(missing))
	for _, principal := range missing {
		missingByID[principal.GetPrincipalId()] = principal
	}
	for principalID, v := range resp.Allowed {
		allowed[principalID] = v
		if principal, ok := missingByID[principalID]; ok {
			s.cache.Set(cacheKeyFromRequest(req.ProjectId, principal, req.PermissionKey), v)
		}
	}

	return &iamv1.CheckPermissionForPrincipalsResponse{Allowed: allowed}, nil
}

// ListEffectivePermissions always forwards to backend. L1 only caches
// resolved (permission_key -> bool) CheckPermission-shaped decisions (design
// doc 6.1's row shape); the list-all endpoint is not part of that cache.
func (s *Server) ListEffectivePermissions(ctx context.Context, req *iamv1.ListEffectivePermissionsRequest) (*iamv1.ListEffectivePermissionsResponse, error) {
	resp, err := s.backend.ListEffectivePermissions(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("nodeagent: forward ListEffectivePermissions: %w", err)
	}
	return resp, nil
}

// cacheKeyFromRequest builds an L1 CacheKey from a request's wire-level
// project_id/principal/permission_key, translating the proto Principal into
// rbac's internal type the same way forwardauth does for JWT claims.
func cacheKeyFromRequest(projectID string, principal *iamv1.Principal, permissionKey string) CacheKey {
	p := principalpb.FromProto(principal)
	return CacheKey{
		ProjectID:     projectID,
		PrincipalType: p.Type,
		PrincipalID:   p.ID,
		PermissionKey: permissionKey,
	}
}
