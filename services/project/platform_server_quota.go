package project

import (
	"context"
	"errors"
	"log/slog"
	"uuid"

	"connectrpc.com/connect/v2"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/lon9/minerva/db/projectrepo"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// quotaReserver moves a Project's reserved quota: *projectrepo.QuotaRepository.
type quotaReserver interface {
	Reserve(ctx context.Context, projectID, kind string, delta int) (int, error)
	Reconcile(ctx context.Context, kind string, actual map[string]int) (projectrepo.ReconcileResult, error)
}

// WithQuotaReserver enables ReserveQuota. Without it the RPC returns
// Unimplemented.
func WithQuotaReserver(r quotaReserver) PlatformOption {
	return func(s *PlatformServer) { s.quotas = r }
}

// ReserveQuota reserves (delta > 0) or returns (delta < 0) units of a quota
// kind for a Project (ADR-0097 "クォータと容量"). The owning services call it
// around creating and deleting resources; the guard is the trusted system
// service, as for the other platform RPCs.
func (s *PlatformServer) ReserveQuota(ctx context.Context, req *projectv1.ReserveQuotaRequest) (*projectv1.ReserveQuotaResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.quotas == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "quota reservation is not enabled")
	}
	msg := req
	if _, err := uuid.Parse(msg.GetProjectId()); err != nil {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "project_id %q is not a UUID", msg.GetProjectId())
	}
	if msg.GetKind() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "kind is required")
	}
	if msg.GetDelta() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "delta must not be zero")
	}

	reserved, err := s.quotas.Reserve(ctx, msg.GetProjectId(), msg.GetKind(), int(msg.GetDelta()))
	if err != nil {
		return nil, quotaError(ctx, err)
	}
	return &projectv1.ReserveQuotaResponse{Reserved: int32(reserved)}, nil
}

func quotaError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, projectrepo.ErrClusterFull):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrInvalidState):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, projectrepo.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, "project not found")
	case errors.Is(err, projectrepo.ErrUnknownQuotaKind):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, nil, "project", err)
	}
}

// ReconcileQuota corrects a kind's reservations from the real resource counts
// the owning service reports (IMP-21). The projectrepo rule that a drift must
// be seen twice before it is written is what makes a count taken around an
// in-flight reservation harmless.
func (s *PlatformServer) ReconcileQuota(ctx context.Context, req *projectv1.ReconcileQuotaRequest) (*projectv1.ReconcileQuotaResponse, error) {
	c, err := caller.FromHeaders(caller.RequestHeaders(ctx))
	if err != nil {
		return nil, err
	}
	if err := c.RequireTrustedSystemService(); err != nil {
		return nil, err
	}
	if s.quotas == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "quota reservation is not enabled")
	}
	msg := req
	if msg.GetKind() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "kind is required")
	}
	actual := make(map[string]int, len(msg.GetCounts()))
	for _, pc := range msg.GetCounts() {
		if _, err := uuid.Parse(pc.GetProjectId()); err != nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, "project_id %q is not a UUID", pc.GetProjectId())
		}
		if pc.GetCount() < 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, "count must not be negative")
		}
		actual[pc.GetProjectId()] += int(pc.GetCount())
	}
	res, err := s.quotas.Reconcile(ctx, msg.GetKind(), actual)
	if err != nil {
		return nil, quotaError(ctx, err)
	}
	if res.Drifted > 0 {
		slog.WarnContext(ctx, "project: quota reservations differ from the real resource count",
			"kind", msg.GetKind(), "drifted", res.Drifted, "corrected", res.Corrected)
	}
	recordQuotaDrift(ctx, msg.GetKind(), res)
	return &projectv1.ReconcileQuotaResponse{Drifted: int32(res.Drifted), Corrected: int32(res.Corrected)}, nil
}

// recordQuotaDrift counts drifted and corrected reservations per kind so a
// leak shows up as a metric before anyone hits the capacity cap.
func recordQuotaDrift(ctx context.Context, kind string, res projectrepo.ReconcileResult) {
	meter := otel.Meter("minerva.project")
	for name, n := range map[string]int{"minerva.project.quota.drifted": res.Drifted, "minerva.project.quota.corrected": res.Corrected} {
		counter, err := meter.Int64Counter(name, metric.WithDescription("Project quota reservations found differing from (or corrected to) the real resource count"))
		if err != nil {
			continue
		}
		counter.Add(ctx, int64(n), metric.WithAttributes(attribute.String("kind", kind)))
	}
}
