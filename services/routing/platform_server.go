package routing

import (
	"context"
	"log/slog"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/caller"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/proto/paas/routing/v1/routingv1connect"
)

// platformOps is the subset of *PlatformService the Connect handler needs.
type platformOps interface {
	ListAllCustomDomains(ctx context.Context, in PlatformListInput) ([]DomainView, string, error)
	ForceReleaseCustomDomain(ctx context.Context, domainID, reason string) (DomainView, error)
	BlockHostname(ctx context.Context, hostname, reason string) (routingrepo.BlockedHostname, error)
	UnblockHostname(ctx context.Context, hostname string) error
	ListBlockedHostnames(ctx context.Context, pageSize int, pageToken string) ([]routingrepo.BlockedHostname, string, error)
}

// PlatformServer implements RoutingPlatformAdminService. The guard is Platform
// Operator or trusted_system_service status (ADR-0029, read from ForwardAuth's
// headers; the Operator Console calls as a human Operator); no
// IAM CheckPermission call is made, so a tenant credential, whatever roles it
// holds, cannot reach any RPC. cmd/routing-admin must only reach this handler
// through the internal listener, never the public one.
type PlatformServer struct {
	routingv1connect.UnimplementedRoutingPlatformAdminServiceHandler
	ops    platformOps
	logger *slog.Logger

	audit             auditor
	internalProjectID string
	notify            notifier
}

var _ routingv1connect.RoutingPlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer wires a PlatformServer.
func NewPlatformServer(ops platformOps, opts ...PlatformOption) *PlatformServer {
	s := &PlatformServer{ops: ops, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func requireOperatorOrTrusted(ctx context.Context) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	return c.RequireOperatorOrTrustedSystemService()
}

func (s *PlatformServer) ListAllCustomDomains(ctx context.Context, req *routingv1.ListAllCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
	if err := requireOperatorOrTrusted(ctx); err != nil {
		return nil, err
	}
	state, ok := stateFromFilter(req.GetState())
	if !ok {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "state %q is not one of PENDING_DNS, PROVISIONING, ACTIVE, DNS_MISCONFIGURED, FAILED, EXPIRED, RELEASED, DELETING", req.GetState())
	}
	views, next, err := s.ops.ListAllCustomDomains(ctx, PlatformListInput{
		Hostname:  req.GetHostname(),
		ProjectID: req.GetProjectId(),
		State:     state,
		PageSize:  int(req.GetPageSize()),
		PageToken: req.GetPageToken(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*routingv1.CustomDomain, len(views))
	for i, v := range views {
		out[i] = domainToProto(v)
	}
	return &routingv1.ListCustomDomainsResponse{CustomDomains: out, NextPageToken: next}, nil
}

func (s *PlatformServer) ForceReleaseCustomDomain(ctx context.Context, req *routingv1.ForceReleaseCustomDomainRequest) (*routingv1.CustomDomain, error) {
	if err := requireOperatorOrTrusted(ctx); err != nil {
		return nil, err
	}
	view, err := s.ops.ForceReleaseCustomDomain(ctx, req.GetCustomDomainId(), req.GetReason())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, view.ProjectID, auditActionDomainForceRelease, auditResourceDomain, view.ID,
		auditMetadata(map[string]string{"hostname": view.Hostname, "reason": req.GetReason()}))
	// The operator's reason stays in the audit log; it is an internal note.
	s.notify.domainEvent(ctx, notificationEventTypeForceReleased, view.ProjectID, view.ID, view.Hostname)
	return domainToProto(view), nil
}

func (s *PlatformServer) BlockHostname(ctx context.Context, req *routingv1.BlockHostnameRequest) (*routingv1.BlockedHostname, error) {
	if err := requireOperatorOrTrusted(ctx); err != nil {
		return nil, err
	}
	b, err := s.ops.BlockHostname(ctx, req.GetHostname(), req.GetReason())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, s.internalProjectID, auditActionHostnameBlock, auditResourceBlocked, b.Hostname,
		auditMetadata(map[string]string{"reason": req.GetReason()}))
	return blockedToProto(b), nil
}

func (s *PlatformServer) UnblockHostname(ctx context.Context, req *routingv1.UnblockHostnameRequest) (*routingv1.UnblockHostnameResponse, error) {
	if err := requireOperatorOrTrusted(ctx); err != nil {
		return nil, err
	}
	if err := s.ops.UnblockHostname(ctx, req.GetHostname()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, s.internalProjectID, auditActionHostnameUnblock, auditResourceBlocked, req.GetHostname(), "")
	return &routingv1.UnblockHostnameResponse{}, nil
}

func (s *PlatformServer) ListBlockedHostnames(ctx context.Context, req *routingv1.ListBlockedHostnamesRequest) (*routingv1.ListBlockedHostnamesResponse, error) {
	if err := requireOperatorOrTrusted(ctx); err != nil {
		return nil, err
	}
	entries, next, err := s.ops.ListBlockedHostnames(ctx, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*routingv1.BlockedHostname, len(entries))
	for i, b := range entries {
		out[i] = blockedToProto(b)
	}
	return &routingv1.ListBlockedHostnamesResponse{BlockedHostnames: out, NextPageToken: next}, nil
}

func (s *PlatformServer) connectError(ctx context.Context, err error) error {
	return mapError(ctx, s.logger, err)
}

func blockedToProto(b routingrepo.BlockedHostname) *routingv1.BlockedHostname {
	return &routingv1.BlockedHostname{Hostname: b.Hostname, Reason: b.Reason, CreateTime: timestamppb.New(b.CreatedAt)}
}
