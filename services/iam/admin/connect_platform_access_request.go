package admin

import (
	"context"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// platformAccessRequests is the subset of *AccessRequestService
// PlatformServer's access-request RPCs need (ADR-0023).
type platformAccessRequests interface {
	Create(ctx context.Context, projectID string, requester rbac.Principal, roleID, reason string) (repo.ProjectAccessRequest, error)
	Withdraw(ctx context.Context, id, requesterID string) (repo.ProjectAccessRequest, error)
	ListForOperators(ctx context.Context, pageSize int, pageToken string) ([]repo.ProjectAccessRequest, string, error)
}

// CreateAccessRequest is IamAdminService's former RPC of the same name,
// moved here (ADR-0023) so Operator Console - its only real caller - never
// depends on the public "web" entryPoint. Unlike design doc 10.5's original
// "anyone may ask" intent, this surface gates it with requireOperator like
// every other RPC here (ADR-0023 Decision 2).
func (s *PlatformServer) CreateAccessRequest(ctx context.Context, req *iamv1.CreateAccessRequestRequest) (_ *iamv1.AccessRequest, err error) {
	rec := auditRecord{action: auditActionAccessRequestCreate, resourceType: auditResourceAccessRequest, projectID: req.GetProjectId()}
	defer s.settleAudit(ctx, &rec, &err)
	requester, err := s.requireOperator(ctx)
	if err != nil {
		return nil, err
	}
	rec.metadata = accessRequestMetadata(requester, req.GetRequestedRoleId())
	accessRequest, err := s.accessRequests.Create(ctx, req.GetProjectId(), requester, req.GetRequestedRoleId(), req.GetReason())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = accessRequest.ID
	s.recordAccessRequestCreatedEvent(ctx, accessRequest.ProjectID)
	return accessRequestToProto(accessRequest), nil
}

// WithdrawAccessRequest never trusts a request field for the requester's
// identity, same as CreateAccessRequest - the underlying repository CAS
// (ProjectAccessRequestRepository.Withdraw) independently enforces that only
// the request's own requester may withdraw it.
//
// The request names an access request, not a project, so the audit event's
// project is known only once a withdrawal has happened: a refused or failed call
// records nothing.
func (s *PlatformServer) WithdrawAccessRequest(ctx context.Context, req *iamv1.WithdrawAccessRequestRequest) (_ *iamv1.AccessRequest, err error) {
	rec := auditRecord{action: auditActionAccessRequestWithdraw, resourceType: auditResourceAccessRequest}
	defer s.settleAudit(ctx, &rec, &err)
	requester, err := s.requireOperator(ctx)
	if err != nil {
		return nil, err
	}
	accessRequest, err := s.accessRequests.Withdraw(ctx, req.GetAccessRequestId(), requester.ID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.projectID, rec.resourceID = accessRequest.ProjectID, accessRequest.ID
	rec.metadata = accessRequestMetadata(rbac.Principal{Type: accessRequest.RequesterPrincipalType, ID: accessRequest.RequesterPrincipalID}, accessRequest.RequestedRoleID)
	return accessRequestToProto(accessRequest), nil
}

// ListAccessRequests is the Operator-shared, project_id-less queue
// (ADR-0023 Decision 2) - distinct from IamAdminService.ListAccessRequests's
// project-scoped RPC of the same name.
func (s *PlatformServer) ListAccessRequests(ctx context.Context, req *iamv1.ListPlatformAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	requests, nextPageToken, err := s.accessRequests.ListForOperators(ctx, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoRequests := make([]*iamv1.AccessRequest, len(requests))
	for i, r := range requests {
		protoRequests[i] = accessRequestToProto(r)
	}
	return &iamv1.ListAccessRequestsResponse{AccessRequests: protoRequests, NextPageToken: nextPageToken}, nil
}
