package metering

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/pkg/caller"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/rbac"
	meteringv1 "github.com/lon9/minerva/proto/paas/metering/v1"
	"github.com/lon9/minerva/proto/paas/metering/v1/meteringv1connect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// usageOps is the query the Connect handler needs.
type usageOps interface {
	GetProjectUsage(ctx context.Context, q UsageQuery) (UsageResult, error)
}

// OrganizationRoles looks up a principal's role in an Organization.
type OrganizationRoles interface {
	// OrganizationRole returns "owner" or "member", or "" when principalID is not a member of
	// organizationID.
	OrganizationRole(ctx context.Context, organizationID, principalID string) (string, error)
}

// organizationOwnerRole is the organization_members role that may read a deleted Project's usage.
const organizationOwnerRole = "owner"

// Server implements meteringv1connect.MeteringServiceHandler.
type Server struct {
	usage  usageOps
	authz  permcheck.Checker
	audit  auditlog.Recorder
	roles  OrganizationRoles
	logger *slog.Logger
}

// ServerOption customises a Server.
type ServerOption func(*Server)

// WithAuditRecorder makes the Server record an outcome=denied event when a caller lacks the
// usage permission (ADR-0133). Without it, or with a nil recorder, nothing is recorded.
// Recording never changes an RPC's result.
func WithAuditRecorder(r auditlog.Recorder) ServerOption {
	return func(s *Server) {
		if r != nil {
			s.audit = r
		}
	}
}

// WithOrganizationRoles enables GetOrganizationProjectUsage, which decides authorization from
// the caller's role in the Organization. Without it that RPC is Unimplemented.
func WithOrganizationRoles(r OrganizationRoles) ServerOption {
	return func(s *Server) { s.roles = r }
}

var _ meteringv1connect.MeteringServiceHandler = (*Server)(nil)

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent UDS first,
// direct IAM Authz as fallback, ADR-0012).
func NewServer(usage usageOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{usage: usage, authz: authz, audit: auditlog.Discard, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds PermissionUsageRead on projectID. Every RPC
// calls it first, so an unauthorised caller learns nothing about the Project's usage.
func (s *Server) requirePermission(ctx context.Context, projectID string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "metering", projectID, PermissionUsageRead, permcheck.WithDeniedAudit(s.audit))
}

func (s *Server) GetProjectUsage(ctx context.Context, req *meteringv1.GetProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	q, err := usageQueryFromProto(req)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	result, err := s.usage.GetProjectUsage(ctx, q)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return usageResultToProto(result), nil
}

// GetOrganizationProjectUsage returns a Project's usage to an owner of the Organization the rows
// were recorded under. It exists because a deleted Project's role bindings are gone, so
// GetProjectUsage can no longer authorize its former members (DES-20, IMP-49).
func (s *Server) GetOrganizationProjectUsage(ctx context.Context, req *meteringv1.GetOrganizationProjectUsageRequest) (*meteringv1.GetProjectUsageResponse, error) {
	if s.roles == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "metering: organization usage is not enabled")
	}
	msg := req
	if msg.GetOrganizationId() == "" || msg.GetProjectId() == "" {
		return nil, s.connectError(ctx, invalidArgument("organization_id and project_id must not be empty"))
	}
	c, err := caller.FromContext(ctx)
	if err != nil {
		return nil, err
	}
	role, err := s.roles.OrganizationRole(ctx, msg.GetOrganizationId(), c.Principal.ID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	// Only a User acts as an owner (a ServiceAccount can be stored as one).
	if role != organizationOwnerRole || c.Principal.Type != rbac.PrincipalUser {
		return nil, connect.NewError(connect.CodePermissionDenied, "permission denied")
	}
	q, err := usageQueryFromProto(&meteringv1.GetProjectUsageRequest{
		ProjectId: msg.GetProjectId(), StartTime: msg.GetStartTime(), EndTime: msg.GetEndTime(), Granularity: msg.GetGranularity(),
		Meters: msg.GetMeters(), GroupBy: msg.GetGroupBy(), Services: msg.GetServices(),
	})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	q.OrganizationID = msg.GetOrganizationId()
	result, err := s.usage.GetProjectUsage(ctx, q)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return usageResultToProto(result), nil
}

func (s *Server) ListMeters(ctx context.Context, req *meteringv1.ListMetersRequest) (*meteringv1.ListMetersResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId()); err != nil {
		return nil, err
	}
	defs := Meters()
	out := make([]*meteringv1.Meter, len(defs))
	for i, m := range defs {
		out[i] = &meteringv1.Meter{Name: m.Name, Unit: m.Unit, Service: m.Service}
	}
	return &meteringv1.ListMetersResponse{Meters: out}, nil
}

func (s *Server) connectError(ctx context.Context, err error) error {
	if errors.Is(err, ErrInvalidArgument) {
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}
	return connecterr.Internal(ctx, s.logger, "metering", err)
}

func usageQueryFromProto(in *meteringv1.GetProjectUsageRequest) (UsageQuery, error) {
	if in.GetStartTime() == nil || in.GetEndTime() == nil {
		return UsageQuery{}, invalidArgument("start and end are required")
	}
	var granularity Granularity
	switch in.GetGranularity() {
	case meteringv1.Granularity_GRANULARITY_HOUR:
		granularity = GranularityHour
	case meteringv1.Granularity_GRANULARITY_DAY:
		granularity = GranularityDay
	case meteringv1.Granularity_GRANULARITY_MONTH:
		granularity = GranularityMonth
	default:
		return UsageQuery{}, invalidArgument("granularity must be HOUR, DAY or MONTH")
	}
	groupBy := GroupByNone
	switch in.GetGroupBy() {
	case meteringv1.GroupBy_GROUP_BY_UNSPECIFIED, meteringv1.GroupBy_GROUP_BY_NONE:
	case meteringv1.GroupBy_GROUP_BY_SERVICE:
		groupBy = GroupByService
	default:
		return UsageQuery{}, invalidArgument("unknown group_by %v", in.GetGroupBy())
	}
	return UsageQuery{
		ProjectID: in.GetProjectId(), Start: in.GetStartTime().AsTime(), End: in.GetEndTime().AsTime(),
		Granularity: granularity, Meters: in.GetMeters(), GroupBy: groupBy, Services: in.GetServices(),
	}, nil
}

func usageResultToProto(r UsageResult) *meteringv1.GetProjectUsageResponse {
	series := make([]*meteringv1.UsageSeries, len(r.Series))
	for i, s := range r.Series {
		points := make([]*meteringv1.UsagePoint, len(s.Points))
		for j, p := range s.Points {
			point := &meteringv1.UsagePoint{StartTime: timestamppb.New(p.Start), Complete: p.Complete}
			if p.Quantity != nil {
				q := p.Quantity.String()
				point.Quantity = &q
			}
			points[j] = point
		}
		series[i] = &meteringv1.UsageSeries{Meter: s.Meter, Service: s.Service, Unit: s.Unit, Points: points}
	}
	return &meteringv1.GetProjectUsageResponse{Series: series, IncompletePeriods: int32(r.IncompletePeriods)}
}
