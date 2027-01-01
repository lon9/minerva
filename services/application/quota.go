package application

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// quotaKindApplication is Project Service's quota kind for Application CRDs
// (projectrepo.QuotaKindApplication). One reserved unit is one Application.
const quotaKindApplication = "application"

// QuotaReserver reserves (delta > 0) or returns (delta < 0) Application units
// of a Project on its workload cluster (ADR-0097 "クォータと容量"). A refused
// reservation is ErrQuotaExceeded.
type QuotaReserver interface {
	ReserveApplications(ctx context.Context, projectID string, delta int) error
}

// WithQuota makes CreateApplication reserve one unit per Application and
// DeleteApplication return it. Without it nothing is enforced, which is only
// right while Project Service is not wired in.
func WithQuota(q QuotaReserver) Option {
	return func(s *Service) { s.quota = q }
}

// returnApplicationUnits hands units back after the Application they were
// reserved for is gone, or never came to exist. The Application is already
// settled either way, so a failure is logged rather than failing the request;
// the unit stays reserved until the next
// quota reports correct it (pkg/quotareport).
func (s *Service) returnApplicationUnits(ctx context.Context, projectID string, units int) {
	if s.quota == nil || units == 0 {
		return
	}
	// The request may be the very thing that was cancelled.
	if err := s.quota.ReserveApplications(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "application: return application quota", "project_id", projectID, "units", units, "error", err)
	}
}

// quotaKindVolume is Project Service's quota kind for Volume CRDs (projectrepo.QuotaKindVolume).
// One reserved unit is one Volume, whatever its size (ADR-0176).
const quotaKindVolume = "volume"

// VolumeQuotaReserver reserves (delta > 0) or returns (delta < 0) Volume units of a Project on its
// workload cluster. A refused reservation is ErrQuotaExceeded.
type VolumeQuotaReserver interface {
	ReserveVolumes(ctx context.Context, projectID string, delta int) error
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

func (r *ProjectQuotaReserver) ReserveApplications(ctx context.Context, projectID string, delta int) error {
	_, err := r.client.ReserveQuota(ctx, &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: quotaKindApplication, Delta: int32(delta)})
	if status.Code(err) == codes.ResourceExhausted {
		return errors.Join(ErrQuotaExceeded, err)
	}
	if status.Code(err) == codes.FailedPrecondition {
		return errors.Join(ErrProjectNotActive, err)
	}
	return err
}

var _ VolumeQuotaReserver = (*ProjectQuotaReserver)(nil)

func (r *ProjectQuotaReserver) ReserveVolumes(ctx context.Context, projectID string, delta int) error {
	_, err := r.client.ReserveQuota(ctx, &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: quotaKindVolume, Delta: int32(delta)})
	if status.Code(err) == codes.ResourceExhausted {
		return errors.Join(ErrQuotaExceeded, err)
	}
	if status.Code(err) == codes.FailedPrecondition {
		return errors.Join(ErrProjectNotActive, err)
	}
	return err
}
