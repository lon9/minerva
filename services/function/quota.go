package function

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// quotaKindFunction is Project Service's quota kind for Function CRDs
// (projectrepo.QuotaKindFunction). One reserved unit is one Function.
const quotaKindFunction = "function"

// QuotaReserver reserves (delta > 0) or returns (delta < 0) Function units of a
// Project on its workload cluster (ADR-0097 "クォータと容量"). A refused
// reservation is ErrQuotaExceeded.
type QuotaReserver interface {
	ReserveFunctions(ctx context.Context, projectID string, delta int) error
}

// WithQuota makes CreateFunction reserve one unit per Function and
// DeleteFunction return it. Without it nothing is enforced, which is only right
// while Project Service is not wired in.
func WithQuota(q QuotaReserver) Option {
	return func(s *Service) { s.quota = q }
}

// returnFunctionUnits hands units back after the Function they were reserved
// for is gone, or never came to exist. The Function is already settled either
// way, so a failure is logged rather than failing the request; the unit stays
// reserved until the Project is deleted.
func (s *Service) returnFunctionUnits(ctx context.Context, projectID string, units int) {
	if s.quota == nil || units == 0 {
		return
	}
	// The request may be the very thing that was cancelled.
	if err := s.quota.ReserveFunctions(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "function: return function quota", "project_id", projectID, "units", units, "error", err)
	}
}

// platformQuotaClient is the subset of ProjectPlatformAdminService's client
// ProjectQuotaReserver needs.
type platformQuotaClient interface {
	ReserveQuota(ctx context.Context, in *projectv1.ReserveQuotaRequest, opts ...grpc.CallOption) (*projectv1.ReserveQuotaResponse, error)
}

// ProjectQuotaReserver implements QuotaReserver over Project Service's
// ProjectPlatformAdminService.ReserveQuota.
type ProjectQuotaReserver struct{ client platformQuotaClient }

var _ QuotaReserver = (*ProjectQuotaReserver)(nil)

func NewProjectQuotaReserver(c platformQuotaClient) *ProjectQuotaReserver {
	return &ProjectQuotaReserver{client: c}
}

func (r *ProjectQuotaReserver) ReserveFunctions(ctx context.Context, projectID string, delta int) error {
	_, err := r.client.ReserveQuota(ctx, &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: quotaKindFunction, Delta: int32(delta)})
	if status.Code(err) == codes.ResourceExhausted {
		return errors.Join(ErrQuotaExceeded, err)
	}
	if status.Code(err) == codes.FailedPrecondition {
		return errors.Join(ErrProjectNotActive, err)
	}
	return err
}
