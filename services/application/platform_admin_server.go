package application

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	"github.com/lon9/minerva/proto/paas/application/v1/applicationv1connect"
)

// DefaultMaxOrphanedResources caps how many orphans one ListOrphanedResources
// response carries. Orphans are expected to be rare, so hitting the cap means
// something is wrong at scale and the totals (always complete) are what matter.
const DefaultMaxOrphanedResources = 500

// orphanFinder is the subset of *OrphanReporter PlatformAdminServer needs.
type orphanFinder interface {
	Find(ctx context.Context) (OrphanReport, error)
}

// PlatformAdminServer implements the Operator-or-trusted-system-service ApplicationPlatformAdminService
// on application-admin's internal listener. It is guarded by the is_operator
// claim alone (ADR-0023); it is a separate service from PlatformServer so that
// one only trusted system services reach and this one only Operators reach.
type PlatformAdminServer struct {
	applicationv1connect.UnimplementedApplicationPlatformAdminServiceHandler
	orphans orphanFinder
	maxList int
	now     func() time.Time
	logger  *slog.Logger

	// Every check lists every cluster and calls Project Service, so concurrent
	// callers share the one in flight instead of each starting their own.
	mu       sync.Mutex
	inflight *orphanCheck
}

// orphanCheck is one running check; done closes once report and err are set.
type orphanCheck struct {
	done      chan struct{}
	startedAt time.Time
	report    OrphanReport
	err       error
}

var _ applicationv1connect.ApplicationPlatformAdminServiceHandler = (*PlatformAdminServer)(nil)

// PlatformAdminOption customises a PlatformAdminServer.
type PlatformAdminOption func(*PlatformAdminServer)

// WithMaxOrphanedResources overrides DefaultMaxOrphanedResources.
// A non-positive n keeps the default, so a bad config value cannot panic later.
func WithMaxOrphanedResources(n int) PlatformAdminOption {
	return func(s *PlatformAdminServer) {
		if n > 0 {
			s.maxList = n
		}
	}
}

// NewPlatformAdminServer wires the server. A nil orphans finder is allowed: the
// report needs Project Service, so an instance started without it answers
// FAILED_PRECONDITION rather than not serving the RPC at all.
func NewPlatformAdminServer(orphans orphanFinder, opts ...PlatformAdminOption) *PlatformAdminServer {
	s := &PlatformAdminServer{orphans: orphans, maxList: DefaultMaxOrphanedResources, now: time.Now, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// ListOrphanedResources runs the orphan check on demand and returns the
// orphans. A failure is an error, never an empty list.
func (s *PlatformAdminServer) ListOrphanedResources(ctx context.Context, req *applicationv1.ListOrphanedResourcesRequest) (*applicationv1.ListOrphanedResourcesResponse, error) {
	if err := caller.RequireOperatorOrTrustedSystemServiceFromContext(ctx); err != nil {
		return nil, err
	}
	if s.orphans == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "application: orphan report is not configured (APPLICATION_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR is unset)")
	}
	report, checkedAt, err := s.check(ctx)
	if err != nil {
		if code, ended := connecterr.RequestEnded(ctx); ended {
			return nil, connect.NewError(code, "application: orphan check did not finish")
		}
		s.logger.ErrorContext(ctx, "application: list orphaned resources failed", "error", err)
		return nil, connect.NewError(connect.CodeInternal, "application: orphan check failed")
	}

	resources := report.Resources
	truncated := len(resources) > s.maxList
	if truncated {
		resources = capFairlyByKind(resources, s.maxList)
	}
	resp := &applicationv1.ListOrphanedResourcesResponse{
		Resources: make([]*applicationv1.OrphanedResource, len(resources)),
		Counts:    make([]*applicationv1.OrphanKindCount, 0, len(orphanKinds)),
		Truncated: truncated,
		CheckTime: timestamppb.New(checkedAt),

		UnreachableClusterIds: report.UnreachableClusters,
	}
	for i, r := range resources {
		resp.Resources[i] = orphanedResourceToProto(r)
	}
	for _, kind := range orphanKinds {
		resp.Counts = append(resp.Counts, &applicationv1.OrphanKindCount{Kind: kind, Count: int32(report.Counts[kind])})
	}
	return resp, nil
}

// check returns the result of the check in flight and when it started,
// starting one if none is. The check runs under its own timeout and outlives a
// caller that gives up; each caller waits only as long as its own ctx allows.
func (s *PlatformAdminServer) check(ctx context.Context) (OrphanReport, time.Time, error) {
	s.mu.Lock()
	c := s.inflight
	if c == nil {
		c = &orphanCheck{done: make(chan struct{}), startedAt: s.now()}
		s.inflight = c
		go s.runCheck(context.WithoutCancel(ctx), c)
	}
	s.mu.Unlock()

	select {
	case <-c.done:
		return c.report, c.startedAt, c.err
	case <-ctx.Done():
		return OrphanReport{}, time.Time{}, ctx.Err()
	}
}

// runCheck runs in its own goroutine, outside the handler's panic recovery, so
// a panic here would take down the whole process. It is turned into an error,
// and the deferred cleanup always releases waiters and clears inflight, so one
// bad check can never wedge later ones.
func (s *PlatformAdminServer) runCheck(ctx context.Context, c *orphanCheck) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.ErrorContext(ctx, "application: orphan check panicked", "panic", r)
			c.report, c.err = OrphanReport{}, errors.New("application: orphan check panicked")
		}
		s.mu.Lock()
		s.inflight = nil
		s.mu.Unlock()
		close(c.done)
	}()
	runCtx, cancel := context.WithTimeout(ctx, orphanReportTimeout)
	defer cancel()
	c.report, c.err = s.orphans.Find(runCtx)
}

// capFairlyByKind keeps at most limit resources while leaving every kind that
// has orphans visible. Taking the first limit in kind order would let a mass
// deletion of Environments hide every Application and Build behind them. Each
// round gives every kind that still has rows an equal share of what is left,
// so a small kind's unused share goes to the large ones. The result keeps kind
// order, and each kind's own order.
func capFairlyByKind(resources []OrphanedResource, limit int) []OrphanedResource {
	byKind := map[string][]OrphanedResource{}
	for _, r := range resources {
		byKind[r.Kind] = append(byKind[r.Kind], r)
	}
	taken := map[string]int{}
	budget := limit
	for budget > 0 {
		var active []string
		for _, kind := range orphanKinds {
			if taken[kind] < len(byKind[kind]) {
				active = append(active, kind)
			}
		}
		if len(active) == 0 {
			break
		}
		share := max(budget/len(active), 1)
		for _, kind := range active {
			n := min(share, len(byKind[kind])-taken[kind], budget)
			taken[kind] += n
			budget -= n
		}
	}
	out := make([]OrphanedResource, 0, limit)
	for _, kind := range orphanKinds {
		out = append(out, byKind[kind][:taken[kind]]...)
	}
	return out
}

func orphanedResourceToProto(r OrphanedResource) *applicationv1.OrphanedResource {
	out := &applicationv1.OrphanedResource{
		Kind: r.Kind, Name: r.Name, Namespace: r.Namespace, ClusterId: r.ClusterID,
		ProjectId: r.ProjectID, EnvironmentId: r.EnvironmentID,
		ProjectMissing: r.ProjectMissing, EnvironmentMissing: r.EnvironmentMissing,
	}
	// A zero time is "no timestamp", not the Unix epoch.
	if !r.CreatedAt.IsZero() {
		out.CreateTime = timestamppb.New(r.CreatedAt)
	}
	return out
}
