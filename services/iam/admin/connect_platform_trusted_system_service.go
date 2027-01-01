package admin

import (
	"context"
	"errors"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// platformTrustedSystemServices is the subset of *TrustedSystemServiceService
// PlatformServer's trusted system service registry RPCs
// (RegisterTrustedSystemService/RevokeTrustedSystemService/
// ListTrustedSystemServices) need (ADR-0025). Whether a caller is a trusted
// system service is not asked here: that is the caller's claim (ADR-0049).
type platformTrustedSystemServices interface {
	Register(ctx context.Context, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup string) error
	Revoke(ctx context.Context, serviceAccountID string) error
	SetOperatorNotificationRecipient(ctx context.Context, serviceAccountID string, receives bool) error
	List(ctx context.Context, pageSize int, pageToken string) ([]repo.TrustedSystemService, string, error)
	GetByServiceName(ctx context.Context, serviceName string) (repo.TrustedSystemService, error)
	GetByServiceAccountID(ctx context.Context, serviceAccountID string) (repo.TrustedSystemService, error)
	GrantableRoles(ctx context.Context, serviceName string) ([]string, error)
	SetLifecycle(ctx context.Context, serviceName string, lifecycle repo.ServiceLifecycle) error
	ListLifecycles(ctx context.Context) ([]repo.RegisteredService, error)
}

// RegisterTrustedSystemService requires the caller to be an existing
// Operator (ADR-0025 Decision 3, same shape as GrantOperator) - granted_by
// is always the resolved caller, never a request field.
func (s *PlatformServer) RegisterTrustedSystemService(ctx context.Context, req *iamv1.RegisterTrustedSystemServiceRequest) (_ *iamv1.RegisterTrustedSystemServiceResponse, err error) {
	rec := s.platformScopeRecord(auditActionTrustedSystemServiceRegister, auditResourceTrustedSystemService, req.GetServiceAccountId())
	rec.metadata = trustedSystemServiceMetadata(req.GetServiceName(), req.GetOperatorEndpoint(), req.GetServiceGroup(), false)
	defer s.settleAudit(ctx, &rec, &err)
	caller, err := s.requireOperator(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.trustedSystemServices.Register(ctx, req.GetServiceAccountId(), caller.ID, req.GetServiceName(), req.GetOperatorEndpoint(), req.GetServiceGroup()); err != nil {
		if errors.Is(err, ErrRegistryUpdated) {
			rec.metadata = trustedSystemServiceMetadata(req.GetServiceName(), req.GetOperatorEndpoint(), req.GetServiceGroup(), true)
		}
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.RegisterTrustedSystemServiceResponse{}, nil
}

// GetTrustedSystemServiceByName resolves service_name's registered
// operator_endpoint (ADR-0029/0030's "service name -> endpoint" registry).
// Both a human Operator (Operator Console's service list) and a trusted
// system service itself (Project Service's EnableService, resolving another
// service's endpoint before calling its ServiceOperatorService) are valid
// callers.
func (s *PlatformServer) GetTrustedSystemServiceByName(ctx context.Context, req *iamv1.GetTrustedSystemServiceByNameRequest) (*iamv1.TrustedSystemService, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	trusted, err := s.trustedSystemServices.GetByServiceName(ctx, req.GetServiceName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return trustedSystemServiceToProto(trusted), nil
}

// RevokeTrustedSystemService relies on TrustedSystemServiceService.Revoke's
// idempotent DELETE - unlike RevokeOperator there is no "last one" floor to
// enforce (ADR-0025 does not specify one).
func (s *PlatformServer) RevokeTrustedSystemService(ctx context.Context, req *iamv1.RevokeTrustedSystemServiceRequest) (_ *iamv1.RevokeTrustedSystemServiceResponse, err error) {
	rec := s.platformScopeRecord(auditActionTrustedSystemServiceRevoke, auditResourceTrustedSystemService, req.GetServiceAccountId())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := s.trustedSystemServices.Revoke(ctx, req.GetServiceAccountId()); err != nil {
		if errors.Is(err, ErrRegistryUpdated) {
			rec.metadata = registryUpdatedMetadata()
		}
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.RevokeTrustedSystemServiceResponse{}, nil
}

// SetOperatorNotificationRecipient (ADR-0126) is human-Operator-only, like
// Register/RevokeTrustedSystemService: it decides who is delivered OPERATOR-scope
// notifications, so an automation service account must not enrol itself.
func (s *PlatformServer) SetOperatorNotificationRecipient(ctx context.Context, req *iamv1.SetOperatorNotificationRecipientRequest) (_ *iamv1.SetOperatorNotificationRecipientResponse, err error) {
	rec := s.platformScopeRecord(auditActionTrustedSystemServiceSetNotificationRecipient, auditResourceTrustedSystemService, req.GetServiceAccountId())
	rec.metadata = auditMetadata(map[string]any{"receives": req.GetReceives()})
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	if err := s.trustedSystemServices.SetOperatorNotificationRecipient(ctx, req.GetServiceAccountId(), req.GetReceives()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.SetOperatorNotificationRecipientResponse{}, nil
}

func (s *PlatformServer) ListTrustedSystemServices(ctx context.Context, req *iamv1.ListTrustedSystemServicesRequest) (*iamv1.ListTrustedSystemServicesResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	services, nextPageToken, err := s.trustedSystemServices.List(ctx, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoServices := make([]*iamv1.TrustedSystemService, len(services))
	for i, svc := range services {
		protoServices[i] = trustedSystemServiceToProto(svc)
	}
	return &iamv1.ListTrustedSystemServicesResponse{TrustedSystemServices: protoServices, NextPageToken: nextPageToken}, nil
}

func trustedSystemServiceToProto(s repo.TrustedSystemService) *iamv1.TrustedSystemService {
	p := &iamv1.TrustedSystemService{
		ServiceAccountId: s.ServiceAccountID,
		GrantedBy:        s.GrantedBy,
		GrantTime:        timestamppb.New(s.GrantedAt),

		ReceivesOperatorNotifications: s.ReceivesOperatorNotifications,
	}
	if s.ServiceName != nil {
		p.ServiceName = *s.ServiceName
	}
	if s.OperatorEndpoint != nil {
		p.OperatorEndpoint = *s.OperatorEndpoint
	}
	if s.ServiceGroup != nil {
		p.ServiceGroup = *s.ServiceGroup
	}
	return p
}
