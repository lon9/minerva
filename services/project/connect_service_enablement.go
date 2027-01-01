package project

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/projectrepo"
	commonv1 "github.com/lon9/minerva/proto/paas/common/v1"
	projectv1 "github.com/lon9/minerva/proto/paas/project/v1"
)

// enablementSettle is how long after IAM applied an enablement it is reported
// AVAILABLE: the Node Agent may still hold a refusal for its L1 TTL (5s, design
// doc 6.5).
const enablementSettle = 5 * time.Second

func enabledServiceToProto(e projectrepo.ServiceEnablement, now time.Time) *projectv1.EnabledService {
	status := &commonv1.ResourceStatus{
		Phase:   commonv1.ResourcePhase_RESOURCE_PHASE_IN_PROGRESS,
		Reason:  "Enabling",
		Message: "the enablement has not reached authorization yet",
	}
	if e.PropagatedAt != nil && now.Sub(*e.PropagatedAt) >= enablementSettle {
		status = &commonv1.ResourceStatus{Phase: commonv1.ResourcePhase_RESOURCE_PHASE_AVAILABLE}
	}
	return &projectv1.EnabledService{
		Status:      status,
		ProjectId:   e.ProjectID,
		ServiceName: e.ServiceName,
		EnableTime:  timestamppb.New(e.EnabledAt),
		EnabledBy:   e.EnabledBy,
	}
}

func (s *Server) EnableService(ctx context.Context, req *projectv1.EnableServiceRequest) (*projectv1.EnableServiceResponse, error) {
	target := auditTarget{action: auditActionServiceEnable, resourceType: auditResourceService, projectID: req.GetProjectId(), resourceID: req.GetServiceName()}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionServiceEnable); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	enabledBy, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.enablements.EnableService(ctx, req.GetProjectId(), req.GetServiceName(), enabledBy)
	s.recordResult(ctx, target, err)
	if errors.Is(err, projectrepo.ErrAlreadyEnabled) {
		// The repository's error text is internal; this is also what a caller
		// sees for a Service an earlier enable added as a dependency.
		return nil, connect.Errorf(connect.CodeAlreadyExists, "service %q is already enabled", req.GetServiceName())
	}
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &projectv1.EnableServiceResponse{EnabledService: enabledServiceToProto(e, time.Now())}, nil
}

func (s *Server) DisableService(ctx context.Context, req *projectv1.DisableServiceRequest) (*projectv1.DisableServiceResponse, error) {
	target := auditTarget{action: auditActionServiceDisable, resourceType: auditResourceService, projectID: req.GetProjectId(), resourceID: req.GetServiceName()}
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionServiceDisable); err != nil {
		s.recordRefusal(ctx, target, err)
		return nil, err
	}
	err := s.enablements.DisableService(ctx, req.GetProjectId(), req.GetServiceName())
	s.recordResult(ctx, target, err)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &projectv1.DisableServiceResponse{}, nil
}

func (s *Server) ListEnabledServices(ctx context.Context, req *projectv1.ListEnabledServicesRequest) (*projectv1.ListEnabledServicesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionServiceRead); err != nil {
		return nil, err
	}
	enabled, err := s.enablements.ListEnabledServices(ctx, req.GetProjectId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoEnabled := make([]*projectv1.EnabledService, len(enabled))
	for i, e := range enabled {
		protoEnabled[i] = enabledServiceToProto(e, time.Now())
	}
	return &projectv1.ListEnabledServicesResponse{EnabledServices: protoEnabled}, nil
}

// ListAvailableServices lists what the Project can enable. It needs only the
// read permission ListEnabledServices needs: the list is the same for every
// Project, project_id just says whose permission to check.
func (s *Server) ListAvailableServices(ctx context.Context, req *projectv1.ListAvailableServicesRequest) (*projectv1.ListAvailableServicesResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionServiceRead); err != nil {
		return nil, err
	}
	available, alwaysOn, err := s.enablements.ListAvailableServices(ctx)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	services := make([]*projectv1.AvailableService, len(available))
	for i, a := range available {
		services[i] = &projectv1.AvailableService{
			ServiceName:      a.Name,
			Description:      a.Description,
			RequiredServices: a.Required,
			OptionalServices: a.Optional,
		}
	}
	return &projectv1.ListAvailableServicesResponse{Services: services, AlwaysOnServices: alwaysOn}, nil
}
