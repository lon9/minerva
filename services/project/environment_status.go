package project

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"

	"github.com/lon9/minerva/pkg/resourcestatus"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

const (
	// environmentStatusConcurrency bounds the status lookups one ListEnvironments
	// makes at once.
	environmentStatusConcurrency = 8
	// environmentStatusTimeout bounds one lookup, so an unreachable workload
	// cluster delays a list by at most this long.
	environmentStatusTimeout = 3 * time.Second
)

// EnvironmentStatusReader answers the common status of an Environment from its
// CRD (DES-17, IMP-44). The CRD lives in the workload cluster, so the answer
// comes from Application Service, which already reads it.
type EnvironmentStatusReader interface {
	GetEnvironmentStatus(ctx context.Context, projectID, environmentID, clusterID string) (*commonv1.ResourceStatus, error)
}

type applicationPlatformClient interface {
	GetEnvironmentStatus(ctx context.Context, in *applicationv1.GetEnvironmentStatusRequest, opts ...grpc.CallOption) (*applicationv1.GetEnvironmentStatusResponse, error)
}

// ApplicationEnvironmentStatusReader reads Environment status over
// Application Service's internal ApplicationPlatformService.
type ApplicationEnvironmentStatusReader struct{ client applicationPlatformClient }

func NewApplicationEnvironmentStatusReader(c applicationPlatformClient) *ApplicationEnvironmentStatusReader {
	return &ApplicationEnvironmentStatusReader{client: c}
}

func (r *ApplicationEnvironmentStatusReader) GetEnvironmentStatus(ctx context.Context, projectID, environmentID, clusterID string) (*commonv1.ResourceStatus, error) {
	resp, err := r.client.GetEnvironmentStatus(ctx, &applicationv1.GetEnvironmentStatusRequest{ProjectId: projectID, EnvironmentId: environmentID, ClusterId: clusterID})
	if err != nil {
		return nil, err
	}
	return resp.GetStatus(), nil
}

// WithEnvironmentStatus makes GetEnvironment and ListEnvironments fill
// Environment.status. Without it the field stays empty.
func WithEnvironmentStatus(r EnvironmentStatusReader) ServerOption {
	return func(s *Server) { s.environmentStatus = r }
}

// fillEnvironmentStatuses sets status on each Environment. A lookup that fails
// (an unreachable cluster, an old Application Service) leaves that one status
// empty and is logged: the Environment itself is still correct, so the RPC must
// not fail because of it.
func (s *Server) fillEnvironmentStatuses(ctx context.Context, environments []*projectv1.Environment) {
	if s.environmentStatus == nil {
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, environmentStatusConcurrency)
	for _, e := range environments {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			lookupCtx, cancel := context.WithTimeout(ctx, environmentStatusTimeout)
			defer cancel()
			status, err := s.environmentStatus.GetEnvironmentStatus(lookupCtx, e.GetProjectId(), e.GetEnvironmentId(), e.GetClusterId())
			if err != nil {
				s.logger.WarnContext(ctx, "project: environment status unavailable", slog.String("environment_id", e.GetEnvironmentId()), slog.Any("error", err))
				return
			}
			e.Status = status
		}()
	}
	wg.Wait()
	s.explainMissingWorkloadService(ctx, environments)
}

// workloadServices are the services whose first object creates the Environment's CRD (and so its
// Namespace): each calls envensure.Ensure on create.
var workloadServices = []string{"application", "function", "database", "kv", "config", "workspace"}

const (
	// reasonAwaitingProvisioning mirrors application.ReasonAwaitingProvisioning: the Environment
	// has no CRD yet.
	reasonAwaitingProvisioning = "AwaitingProvisioning"
	// ReasonNoWorkloadServiceEnabled is AwaitingProvisioning on a project where nothing could
	// ever create the first workload, so waiting would never end.
	ReasonNoWorkloadServiceEnabled = "NoWorkloadServiceEnabled"
)

// explainMissingWorkloadService replaces AwaitingProvisioning with a status that says what to do
// when the project has no service enabled that creates workloads. The enabled services are read
// once per project. A lookup that fails leaves the status as it was: an unknown answer must not
// be reported as "nothing is enabled".
func (s *Server) explainMissingWorkloadService(ctx context.Context, environments []*projectv1.Environment) {
	hasWorkloadService := map[string]bool{}
	for _, e := range environments {
		if e.GetStatus().GetReason() != reasonAwaitingProvisioning {
			continue
		}
		has, seen := hasWorkloadService[e.GetProjectId()]
		if !seen {
			has = s.projectHasWorkloadService(ctx, e.GetProjectId())
			hasWorkloadService[e.GetProjectId()] = has
		}
		if !has {
			e.Status = resourcestatus.New(commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, ReasonNoWorkloadServiceEnabled,
				"no service that creates workloads is enabled on the Project: enable application, function or database, "+
					"then create one (the Environment's Namespace is created with the first workload)")
		}
	}
}

// projectHasWorkloadService reports whether the project has a workload service enabled. It
// answers true when the enabled services cannot be listed.
func (s *Server) projectHasWorkloadService(ctx context.Context, projectID string) bool {
	enabled, err := s.enablements.ListEnabledServices(ctx, projectID)
	if err != nil {
		s.logger.WarnContext(ctx, "project: enabled services unavailable for environment status", slog.String("project_id", projectID), slog.Any("error", err))
		return true
	}
	for _, e := range enabled {
		if slices.Contains(workloadServices, e.ServiceName) {
			return true
		}
	}
	return false
}
