package routing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/routingrepo"
	"github.com/lon9/minerva/pkg/connecterr"
	"github.com/lon9/minerva/pkg/etag"
	"github.com/lon9/minerva/pkg/managedlabel"
	"github.com/lon9/minerva/pkg/permcheck"
	"github.com/lon9/minerva/pkg/resourcestatus"
	"github.com/lon9/minerva/pkg/taskowner"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	routingv1 "github.com/lon9/minerva/proto/paas/routing/v1"
	"github.com/lon9/minerva/proto/paas/routing/v1/routingv1connect"
)

// domainOps is the subset of *Service the Connect handler needs.
type domainOps interface {
	CreateCustomDomain(ctx context.Context, in CreateInput) (DomainView, error)
	GetCustomDomain(ctx context.Context, projectID, domainID string) (DomainView, error)
	ListCustomDomains(ctx context.Context, in ListInput) ([]DomainView, string, error)
	GetLimits(ctx context.Context, projectID string) ([]ResourceLimit, error)
	VerifyCustomDomain(ctx context.Context, projectID, domainID string) (DomainView, error)
	UpdateCustomDomainLabels(ctx context.Context, projectID, domainID string, labels map[string]string, tag string) (DomainView, error)
	DeleteCustomDomain(ctx context.Context, projectID, domainID string) (DomainView, error)
}

// Server implements routingv1connect.RoutingServiceHandler.
type Server struct {
	ops    domainOps
	authz  permcheck.Checker
	logger *slog.Logger
	audit  auditor
	// tasks checks the task_id of a create; nil refuses one.
	tasks taskowner.Checker
}

var _ routingv1connect.RoutingServiceHandler = (*Server)(nil)

// WithTaskChecker lets resources be created for a Task (ADR-0157). A nil
// checker refuses a task_id.
func WithTaskChecker(checker taskowner.Checker) ServerOption {
	return func(s *Server) { s.tasks = checker }
}

// NewServer wires a Server. authz is typically a *pkg/authz.Client (Node Agent
// UDS first, direct IAM Authz as fallback, ADR-0012).
func NewServer(ops domainOps, authz permcheck.Checker, opts ...ServerOption) *Server {
	s := &Server{ops: ops, authz: authz, logger: slog.Default()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// requirePermission denies unless the caller holds permissionKey on projectID.
// Authorisation is always on the request's project_id, before the service
// looks at any id, so an unauthorised caller learns nothing about which exist.
func (s *Server) requirePermission(ctx context.Context, projectID, permissionKey string) error {
	return permcheck.Require(ctx, s.logger, s.authz, "routing", projectID, permissionKey, permcheck.WithDeniedAudit(s.audit.rec))
}

func (s *Server) CreateCustomDomain(ctx context.Context, req *routingv1.CreateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainCreate); err != nil {
		return nil, err
	}
	taskID := req.GetTaskId()
	// What a Task owns is deleted without anyone asking again, so creating it
	// needs the permission to delete it (ADR-0157).
	if taskID != "" {
		if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainDelete); err != nil {
			return nil, err
		}
	}
	in := CreateInput{
		TaskID:        taskID,
		ProjectID:     req.GetProjectId(),
		EnvironmentID: req.GetEnvironmentId(),
		Target:        createTarget(req),
		Hostname:      req.GetHostname(),
		Labels:        req.GetLabels(),
	}
	view, err := taskowner.Create(ctx, s.tasks, in.ProjectID, taskID,
		func() (DomainView, error) { return s.ops.CreateCustomDomain(ctx, in) },
		func(ctx context.Context, view DomainView) error {
			_, err := s.ops.DeleteCustomDomain(ctx, view.ProjectID, view.ID)
			return err
		})
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, view.ProjectID, auditActionDomainCreate, auditResourceDomain, view.ID, auditMetadata(map[string]string{"hostname": view.Hostname}))
	return domainToProto(view), nil
}

func (s *Server) GetCustomDomain(ctx context.Context, req *routingv1.GetCustomDomainRequest) (*routingv1.CustomDomain, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainRead); err != nil {
		return nil, err
	}
	view, err := s.ops.GetCustomDomain(ctx, req.GetProjectId(), req.GetCustomDomainId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return domainToProto(view), nil
}

func (s *Server) GetLimits(ctx context.Context, req *routingv1.GetLimitsRequest) (*routingv1.GetLimitsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainRead); err != nil {
		return nil, err
	}
	limits, err := s.ops.GetLimits(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	out := make([]*commonv1.ResourceLimit, 0, len(limits))
	for _, l := range limits {
		out = append(out, &commonv1.ResourceLimit{Resource: l.Resource, Limit: int32(l.Limit), Used: int32(l.Used)})
	}
	return &routingv1.GetLimitsResponse{Limits: out}, nil
}

func (s *Server) ListCustomDomains(ctx context.Context, req *routingv1.ListCustomDomainsRequest) (*routingv1.ListCustomDomainsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainRead); err != nil {
		return nil, err
	}
	target, err := listTarget(req)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	views, next, err := s.ops.ListCustomDomains(ctx, ListInput{
		ProjectID:     req.GetProjectId(),
		EnvironmentID: req.GetEnvironmentId(),
		Target:        target,
		Hostname:      req.GetHostname(),
		PageSize:      int(req.GetPageSize()),
		PageToken:     req.GetPageToken(),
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

// VerifyCustomDomain needs the create permission: it makes the service run
// DNS lookups on the caller's request, which a read-only role must not drive.
func (s *Server) VerifyCustomDomain(ctx context.Context, req *routingv1.VerifyCustomDomainRequest) (*routingv1.CustomDomain, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainCreate); err != nil {
		return nil, err
	}
	view, err := s.ops.VerifyCustomDomain(ctx, req.GetProjectId(), req.GetCustomDomainId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return domainToProto(view), nil
}

// UpdateCustomDomain changes the labels of a domain: "labels" is the only path an
// update_mask may name, since the hostname and the target are fixed at creation.
func (s *Server) UpdateCustomDomain(ctx context.Context, req *routingv1.UpdateCustomDomainRequest) (*routingv1.CustomDomain, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainUpdate); err != nil {
		return nil, err
	}
	resource := req.GetResource()
	if resource == nil {
		resource = &routingv1.CustomDomain{}
	}
	if err := managedlabel.RequireLabelsOnlyMask(resource, req.GetUpdateMask()); err != nil {
		return nil, s.connectError(ctx, fmt.Errorf("%w: %w", ErrInvalidArgument, err))
	}
	view, err := s.ops.UpdateCustomDomainLabels(ctx, req.GetProjectId(), req.GetCustomDomainId(), resource.GetLabels(), resource.GetEtag())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, view.ProjectID, auditActionDomainUpdate, auditResourceDomain, view.ID, auditMetadata(map[string]string{"hostname": view.Hostname, "changed_fields": "labels"}))
	return domainToProto(view), nil
}

func (s *Server) DeleteCustomDomain(ctx context.Context, req *routingv1.DeleteCustomDomainRequest) (*routingv1.DeleteCustomDomainResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionCustomDomainDelete); err != nil {
		return nil, err
	}
	view, err := s.ops.DeleteCustomDomain(ctx, req.GetProjectId(), req.GetCustomDomainId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.audit.record(ctx, view.ProjectID, auditActionDomainDelete, auditResourceDomain, view.ID, auditMetadata(map[string]string{"hostname": view.Hostname}))
	return &routingv1.DeleteCustomDomainResponse{CustomDomain: domainToProto(view)}, nil
}

// createTarget reads the request's oneof; an unset one yields the zero Target,
// which the service rejects.
func createTarget(req *routingv1.CreateCustomDomainRequest) Target {
	switch t := req.GetTarget().(type) {
	case *routingv1.CreateCustomDomainRequest_ApplicationId:
		return Target{Kind: routingrepo.TargetKindApplication, ID: t.ApplicationId}
	case *routingv1.CreateCustomDomainRequest_FunctionId:
		return Target{Kind: routingrepo.TargetKindFunction, ID: t.FunctionId}
	}
	return Target{}
}

// listTarget turns the two optional filters into one; setting both is an error.
func listTarget(req *routingv1.ListCustomDomainsRequest) (Target, error) {
	app, fn := req.GetApplicationId(), req.GetFunctionId()
	switch {
	case app != "" && fn != "":
		return Target{}, invalidArgument("application_id and function_id cannot be combined")
	case app != "":
		return Target{Kind: routingrepo.TargetKindApplication, ID: app}, nil
	case fn != "":
		return Target{Kind: routingrepo.TargetKindFunction, ID: fn}, nil
	}
	return Target{}, nil
}

func (s *Server) connectError(ctx context.Context, err error) error {
	return mapError(ctx, s.logger, err)
}

// mapError maps service errors to Connect codes. The text of an unexpected
// error is logged server-side and never returned to the caller.
func mapError(ctx context.Context, logger *slog.Logger, err error) error {
	if refused := taskowner.ConnectError(err); refused != nil {
		return refused
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, etag.ErrRequired):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, etag.ErrMismatch):
		return connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
	case errors.Is(err, ErrDomainNotFound), errors.Is(err, ErrTargetNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	case errors.Is(err, ErrInvalidArgument), errors.Is(err, ErrInvalidHostname), errors.Is(err, ErrHostnameBlocked):
		return connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	case errors.Is(err, ErrNotWebApplication), errors.Is(err, ErrInvalidState):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	case errors.Is(err, ErrLimitExceeded):
		return connecterr.WithReason(connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err), connecterr.ReasonQuotaExceeded)
	case errors.Is(err, ErrRateLimited):
		return connect.NewError(connect.CodeResourceExhausted, err.Error()).WithCause(err)
	default:
		return connecterr.Internal(ctx, logger, "routing", err)
	}
}

func domainToProto(v DomainView) *routingv1.CustomDomain {
	out := &routingv1.CustomDomain{
		TaskId:                v.TaskID,
		CustomDomainId:        v.ID,
		ProjectId:             v.ProjectID,
		EnvironmentId:         v.EnvironmentID,
		Hostname:              v.Hostname,
		Status:                statusToProto(v.State, v.FailureReason),
		CertificateExpireTime: optionalTimestamp(v.CertificateNotAfter),
		CreateTime:            timestamppb.New(v.CreatedAt),
		VerifyTime:            optionalTimestamp(v.VerifiedAt),
		Labels:                v.Labels,
		Etag:                  DomainETag(v.Labels),
	}
	switch v.Target.Kind {
	case routingrepo.TargetKindApplication:
		out.Target = &routingv1.CustomDomain_ApplicationId{ApplicationId: v.Target.ID}
	case routingrepo.TargetKindFunction:
		out.Target = &routingv1.CustomDomain_FunctionId{FunctionId: v.Target.ID}
	}
	for _, r := range v.DNSRecords {
		out.DnsRecords = append(out.DnsRecords, &routingv1.DnsRecord{Type: r.Type, Name: r.Name, Value: r.Value})
	}
	if v.LastCheck != nil {
		out.LastCheck = &routingv1.DomainCheck{
			TxtOk:      v.LastCheck.TXTOK,
			TargetOk:   v.LastCheck.TargetOK,
			CaaWarning: v.LastCheck.CAAWarning,
			CheckTime:  timestamppb.New(v.LastCheck.CheckedAt),
		}
	}
	return out
}

func optionalTimestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// statusToProto maps the stored state to the common status (ADR-0136). The
// state's own name is the reason, and the failure cause rides in message.
func statusToProto(s State, failureReason string) *commonv1.ResourceStatus {
	phase, reason := commonv1.ResourcePhase_RESOURCE_PHASE_UNSPECIFIED, "Unknown"
	switch s {
	case StatePendingDNS:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "PendingDNS"
	case StateProvisioning:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS, "Provisioning"
	case StateActive:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE, "Active"
	case StateDNSMisconfigured:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "DNSMisconfigured"
	case StateFailed:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_FAILED, "Failed"
	case StateExpired:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Expired"
	case StateReleased:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_STOPPED, "Released"
	case StateDeleting:
		phase, reason = commonv1.ResourcePhase_RESOURCE_PHASE_DELETING, "Deleting"
	}
	return resourcestatus.New(phase, reason, failureReason)
}

// stateFromFilter reads the platform list filter: one of the stored state
// names, or "" for every live state. Anything else is rejected by the caller.
func stateFromFilter(name string) (State, bool) {
	if name == "" {
		return "", true
	}
	for _, st := range []State{StatePendingDNS, StateProvisioning, StateActive, StateDNSMisconfigured, StateFailed, StateExpired, StateReleased, StateDeleting} {
		if string(st) == strings.ToUpper(name) {
			return st, true
		}
	}
	return "", false
}
