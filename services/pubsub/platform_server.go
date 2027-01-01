package pubsub

import (
	"context"
	"log/slog"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/pubsubrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/platformevents"
	pubsubv1 "github.com/lon9/minerva/proto/paas/pubsub/v1"
	"github.com/lon9/minerva/proto/paas/pubsub/v1/pubsubv1connect"
)

// platformOps is the subset of *PlatformService the Connect handler needs.
type platformOps interface {
	ListAllAccounts(ctx context.Context, in PlatformListInput) ([]pubsubrepo.Account, string, error)
	SuspendAccount(ctx context.Context, projectID, reason string) (pubsubrepo.Account, error)
	ResumeAccount(ctx context.Context, projectID string) (pubsubrepo.Account, error)
}

// PlatformServer implements PubSubPlatformAdminService. The guard is the
// trusted_system_service status (ADR-0025, read from ForwardAuth's headers); no
// IAM CheckPermission call is made, so a tenant credential, whatever roles it
// holds, cannot reach any RPC. cmd/pubsub-admin must only reach this handler
// through the internal listener, never the public one.
type PlatformServer struct {
	pubsubv1connect.UnimplementedPubSubPlatformAdminServiceHandler
	ops    platformOps
	audit  auditor
	notify notifier
	logger *slog.Logger
}

var _ pubsubv1connect.PubSubPlatformAdminServiceHandler = (*PlatformServer)(nil)

// NewPlatformServer wires a PlatformServer.
func NewPlatformServer(ops platformOps, opts ...PlatformOption) *PlatformServer {
	s := &PlatformServer{ops: ops, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func requireTrusted(ctx context.Context) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	return c.RequireTrustedSystemService()
}

// requireOperatorOrTrusted guards the read-only lookups, which do not use the
// caller's identity and so are open to an Operator as well (ADR-0127).
func requireOperatorOrTrusted(ctx context.Context) error {
	c, err := caller.FromContext(ctx)
	if err != nil {
		return err
	}
	return c.RequireOperatorOrTrustedSystemService()
}

func (s *PlatformServer) ListAllAccounts(ctx context.Context, req *pubsubv1.ListAllAccountsRequest) (*pubsubv1.ListAllAccountsResponse, error) {
	if err := requireOperatorOrTrusted(ctx); err != nil {
		return nil, err
	}
	accounts, next, err := s.ops.ListAllAccounts(ctx, PlatformListInput{
		ProjectID:     req.GetProjectId(),
		SuspendedOnly: req.GetSuspendedOnly(),
		PageSize:      int(req.GetPageSize()),
		PageToken:     req.GetPageToken(),
	})
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	out := make([]*pubsubv1.PubSubAccount, len(accounts))
	for i, a := range accounts {
		out[i] = accountToProto(a)
	}
	return &pubsubv1.ListAllAccountsResponse{Accounts: out, NextPageToken: next}, nil
}

func (s *PlatformServer) SuspendAccount(ctx context.Context, req *pubsubv1.SuspendAccountRequest) (*pubsubv1.PubSubAccount, error) {
	if err := requireTrusted(ctx); err != nil {
		return nil, err
	}
	a, err := s.ops.SuspendAccount(ctx, req.GetProjectId(), req.GetReason())
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	s.audit.record(ctx, a.ProjectID, auditActionAccountSuspend, auditResourceAccount, a.ProjectID, auditMetadata(map[string]string{"reason": req.GetReason()}))
	s.notify.accountEvent(ctx, notificationEventTypeAccountSuspended, platformevents.SeverityWarning, a.ProjectID)
	return accountToProto(a), nil
}

func (s *PlatformServer) ResumeAccount(ctx context.Context, req *pubsubv1.ResumeAccountRequest) (*pubsubv1.PubSubAccount, error) {
	if err := requireTrusted(ctx); err != nil {
		return nil, err
	}
	a, err := s.ops.ResumeAccount(ctx, req.GetProjectId())
	if err != nil {
		return nil, mapError(ctx, s.logger, err)
	}
	s.audit.record(ctx, a.ProjectID, auditActionAccountResume, auditResourceAccount, a.ProjectID, "")
	s.notify.accountEvent(ctx, notificationEventTypeAccountResumed, platformevents.SeverityInfo, a.ProjectID)
	return accountToProto(a), nil
}

func accountToProto(a pubsubrepo.Account) *pubsubv1.PubSubAccount {
	out := &pubsubv1.PubSubAccount{
		ProjectId:     a.ProjectID,
		State:         a.State,
		Suspended:     a.SuspendedAt != nil,
		SuspendReason: a.SuspendReason,
		CreateTime:    timestamppb.New(a.CreatedAt),
	}
	if a.SuspendedAt != nil {
		out.SuspendTime = timestamppb.New(*a.SuspendedAt)
	}
	return out
}
