package database

import (
	"context"
	"errors"
	"log/slog"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// quotaKindDatabase is Project Service's quota kind for Database CRDs
// (projectrepo.QuotaKindDatabase). Units are weighted by plan and instances (QuotaUnits).
const quotaKindDatabase = "database"

// haInstances is how many instances a highly available Database runs; the Orchestrator's
// databaseInstances must agree.
const haInstances = 3

// planQuotaUnits weighs a plan by its memory against db.nano's 256MiB (the Orchestrator's
// databasePlans), the resource that bounds how many Databases a workload cluster holds. The
// coefficients are provisional until the capacity measurement (docs/spikes/database-service-capacity-plan.md).
var planQuotaUnits = map[paasv1beta1.DatabasePlan]int{
	paasv1beta1.DatabasePlanNano:   1,
	paasv1beta1.DatabasePlanSmall:  4,
	paasv1beta1.DatabasePlanMedium: 16,
}

// QuotaUnits is what a Database weighs against its workload cluster's capacity: the plan's
// weight times its instances, so one db.nano is one unit.
func QuotaUnits(spec paasv1beta1.DatabaseSpec) int {
	instances := 1
	if spec.HighAvailability {
		instances = haInstances
	}
	return planQuotaUnits[spec.Plan] * instances
}

// QuotaReserver reserves (delta > 0) or returns (delta < 0) Database units of a Project on its
// workload cluster (ADR-0097 "クォータと容量"). A refused reservation is ErrQuotaExceeded.
type QuotaReserver interface {
	ReserveDatabases(ctx context.Context, projectID string, delta int) error
}

// WithQuota makes CreateDatabase reserve a Database's QuotaUnits, UpdateDatabase reserve or return
// the difference, and DeleteDatabase return them.
// Without it nothing is reserved, which is only right while Project Service is not wired in.
func WithQuota(q QuotaReserver) Option {
	return func(s *Service) { s.quota = q }
}

// returnUnits hands units back after the Database they were reserved for is gone, or never came
// to exist. The Database is already settled either way, so a failure is logged rather than
// failing the request; the unit stays reserved until the Project is deleted.
func (s *Service) returnUnits(ctx context.Context, projectID string, units int) {
	if s.quota == nil || units == 0 {
		return
	}
	// The request may be the very thing that was cancelled.
	if err := s.quota.ReserveDatabases(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "database: return database quota", "project_id", projectID, "units", units, "error", err)
	}
}

// platformQuotaClient is the subset of ProjectPlatformAdminService's client ProjectQuotaReserver
// needs.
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

func (r *ProjectQuotaReserver) ReserveDatabases(ctx context.Context, projectID string, delta int) error {
	_, err := r.client.ReserveQuota(ctx, &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: quotaKindDatabase, Delta: int32(delta)})
	if status.Code(err) == codes.ResourceExhausted {
		return errors.Join(ErrQuotaExceeded, err)
	}
	if status.Code(err) == codes.FailedPrecondition {
		return errors.Join(ErrProjectNotActive, err)
	}
	return err
}
