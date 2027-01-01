package kv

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

// quotaKindKV is Project Service's quota kind for KVStore CRDs (projectrepo.QuotaKindKV).
const quotaKindKV = "kv"

// quotaUnitMiB is the maxmemory one quota unit stands for: kv.nano is one unit. The weights are
// provisional until the capacity measurement (todo Phase 5, 容量計画).
const quotaUnitMiB = 64

// QuotaUnits is what a KVStore weighs against its workload cluster's capacity: its plan's
// maxmemory over kv.nano's, so kv.nano is 1, kv.small 4 and kv.medium 16.
func QuotaUnits(spec paasv1beta1.KVStoreSpec) int {
	return planMaxmemoryMiB[spec.Plan] / quotaUnitMiB
}

// QuotaReserver reserves (delta > 0) or returns (delta < 0) KVStore units of a Project on its
// workload cluster. A refused reservation is ErrQuotaExceeded.
type QuotaReserver interface {
	ReserveKVStores(ctx context.Context, projectID string, delta int) error
}

// WithQuota makes CreateKVStore reserve a KVStore's QuotaUnits, UpdateKVStore reserve or return
// the difference and DeleteKVStore return them.
func WithQuota(q QuotaReserver) Option {
	return func(s *Service) { s.quota = q }
}

// returnUnits hands units back after the KVStore they were reserved for is gone, or never came
// to exist. A failure is logged rather than failing the request.
func (s *Service) returnUnits(ctx context.Context, projectID string, units int) {
	if s.quota == nil || units == 0 {
		return
	}
	if err := s.quota.ReserveKVStores(context.WithoutCancel(ctx), projectID, -units); err != nil {
		slog.WarnContext(ctx, "kv: return kv quota", "project_id", projectID, "units", units, "error", err)
	}
}

// platformQuotaClient is the subset of ProjectPlatformAdminService's client ProjectQuotaReserver needs.
type platformQuotaClient interface {
	ReserveQuota(ctx context.Context, in *projectv1.ReserveQuotaRequest, opts ...grpc.CallOption) (*projectv1.ReserveQuotaResponse, error)
}

// ProjectQuotaReserver implements QuotaReserver over ProjectPlatformAdminService.ReserveQuota.
type ProjectQuotaReserver struct{ client platformQuotaClient }

var _ QuotaReserver = (*ProjectQuotaReserver)(nil)

func NewProjectQuotaReserver(c platformQuotaClient) *ProjectQuotaReserver {
	return &ProjectQuotaReserver{client: c}
}

func (r *ProjectQuotaReserver) ReserveKVStores(ctx context.Context, projectID string, delta int) error {
	_, err := r.client.ReserveQuota(ctx, &projectv1.ReserveQuotaRequest{ProjectId: projectID, Kind: quotaKindKV, Delta: int32(delta)})
	if status.Code(err) == codes.ResourceExhausted {
		return errors.Join(ErrQuotaExceeded, err)
	}
	if status.Code(err) == codes.FailedPrecondition {
		return errors.Join(ErrProjectNotActive, err)
	}
	return err
}

// usage is what a Project's KVStores add up to.
type usage struct {
	stores       int
	maxmemoryMiB int
}

// usageOf sums kvs, leaving out the one named except (the KVStore being changed).
func usageOf(kvs []paasv1beta1.KVStore, except string) usage {
	var u usage
	for i := range kvs {
		if kvs[i].Name == except {
			continue
		}
		u.stores++
		u.maxmemoryMiB += planMaxmemoryMiB[kvs[i].Spec.Plan]
	}
	return u
}

// checkCreate refuses a new KVStore that would take the Project over any limit.
func (l Limits) checkCreate(others usage, spec paasv1beta1.KVStoreSpec) error {
	if others.stores+1 > l.MaxKVStores {
		return limitExceeded("a project may have at most %d kvstores", l.MaxKVStores)
	}
	return l.checkMemory(others, spec.Plan)
}

// checkGrowth refuses a plan change that takes the Project over its memory limit. Only a bigger
// plan is checked, so a Project over a lowered limit can still shrink what it has.
func (l Limits) checkGrowth(others usage, before, after paasv1beta1.KVStoreSpec) error {
	if planMaxmemoryMiB[after.Plan] <= planMaxmemoryMiB[before.Plan] {
		return nil
	}
	return l.checkMemory(others, after.Plan)
}

func (l Limits) checkMemory(others usage, plan paasv1beta1.KVPlan) error {
	if others.maxmemoryMiB+planMaxmemoryMiB[plan] > l.MaxTotalMaxmemoryMiB {
		return limitExceeded("a project may use at most %d MiB of kvstore memory in total", l.MaxTotalMaxmemoryMiB)
	}
	return nil
}
