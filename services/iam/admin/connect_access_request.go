package admin

import (
	"context"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/platformevents"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/internal/principalpb"
)

// ListAccessRequests exposes who is asking for what role on a project, and
// design doc 10.5 restricts deciding a request to whoever already holds
// RoleBinding-management authority there - the same authority is required
// just to see the queue, not only to act on it.
func (s *Server) ListAccessRequests(ctx context.Context, req *iamv1.ListAccessRequestsRequest) (*iamv1.ListAccessRequestsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionRoleBindingCreate); err != nil {
		return nil, err
	}
	requests, nextPageToken, err := s.accessRequests.List(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoRequests := make([]*iamv1.AccessRequest, len(requests))
	for i, r := range requests {
		protoRequests[i] = accessRequestToProto(r)
	}
	return &iamv1.ListAccessRequestsResponse{AccessRequests: protoRequests, NextPageToken: nextPageToken}, nil
}

// requireAccessRequestDeciderPermission resolves id's owning project (via
// the existing Get lookup) and authorizes the call against
// PermissionRoleBindingCreate - design doc 10.5: "対象Projectで既に
// RoleBinding管理権限を持つ人（通常はOwner）が申請を確認し、承認する", and
// Approve internally creates exactly the role_bindings row CreateRoleBinding
// would, so denying it must behave identically or a caller with no
// RoleBinding authority could grant themselves a role via the access-request
// queue instead of CreateRoleBinding directly.
//
// It fills in rec's project, resource ID and metadata from the request it
// found (the looked-up record, not the caller's claim), so that a refusal or a
// failure afterwards is recorded against the right project.
func (s *Server) requireAccessRequestDeciderPermission(ctx context.Context, id string, rec *auditRecord) (repo.ProjectAccessRequest, error) {
	accessRequest, err := s.accessRequests.Get(ctx, id)
	if err != nil {
		return repo.ProjectAccessRequest{}, s.connectError(ctx, err)
	}
	rec.projectID, rec.resourceID = accessRequest.ProjectID, accessRequest.ID
	rec.metadata = accessRequestMetadata(rbac.Principal{Type: accessRequest.RequesterPrincipalType, ID: accessRequest.RequesterPrincipalID}, accessRequest.RequestedRoleID)
	return accessRequest, s.requirePermission(ctx, accessRequest.ProjectID, PermissionRoleBindingCreate)
}

// ApproveAccessRequest never trusts a request field for the decider's
// identity, for the same reason CreateAccessRequest never trusts one for
// the requester's (design doc 10.5).
func (s *Server) ApproveAccessRequest(ctx context.Context, req *iamv1.ApproveAccessRequestRequest) (_ *iamv1.AccessRequest, err error) {
	rec := auditRecord{action: auditActionAccessRequestApprove, resourceType: auditResourceAccessRequest}
	defer s.settleAudit(ctx, &rec, &err)
	deciderID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := s.requireAccessRequestDeciderPermission(ctx, req.GetAccessRequestId(), &rec)
	if err != nil {
		return nil, err
	}
	// Approval creates a role binding, so the approver is bounded by what they
	// hold, as in CreateRoleBinding (IMP-24).
	if err := s.checkRoleBindingTarget(ctx, rbac.RoleBinding{
		ProjectID: pending.ProjectID,
		Principal: rbac.Principal{Type: pending.RequesterPrincipalType, ID: pending.RequesterPrincipalID},
		RoleID:    pending.RequestedRoleID,
	}); err != nil {
		return nil, err
	}
	accessRequest, err := s.accessRequests.Approve(ctx, req.GetAccessRequestId(), deciderID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordAccessRequestDecisionEvent(ctx, notificationEventTypeAccessRequestApproved, platformevents.SeverityInfo, accessRequest)
	return accessRequestToProto(accessRequest), nil
}

func (s *Server) RejectAccessRequest(ctx context.Context, req *iamv1.RejectAccessRequestRequest) (_ *iamv1.AccessRequest, err error) {
	rec := auditRecord{action: auditActionAccessRequestReject, resourceType: auditResourceAccessRequest}
	defer s.settleAudit(ctx, &rec, &err)
	deciderID, err := callerPrincipalID(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.requireAccessRequestDeciderPermission(ctx, req.GetAccessRequestId(), &rec); err != nil {
		return nil, err
	}
	accessRequest, err := s.accessRequests.Reject(ctx, req.GetAccessRequestId(), deciderID)
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordAccessRequestDecisionEvent(ctx, notificationEventTypeAccessRequestRejected, platformevents.SeverityWarning, accessRequest)
	return accessRequestToProto(accessRequest), nil
}

// accessRequestStatusToProto mirrors principalpb.FromProto's tone: an
// unrecognized status defaults to UNSPECIFIED rather than panicking, though
// in practice repo.ProjectAccessRequest.Status only ever holds one of the
// three known values.
func accessRequestStatusToProto(status string) iamv1.AccessRequestStatus {
	switch status {
	case repo.ProjectAccessRequestStatusPending:
		return iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_PENDING
	case repo.ProjectAccessRequestStatusApproved:
		return iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_APPROVED
	case repo.ProjectAccessRequestStatusRejected:
		return iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_REJECTED
	case repo.ProjectAccessRequestStatusWithdrawn:
		return iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_WITHDRAWN
	default:
		return iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_UNSPECIFIED
	}
}

func accessRequestToProto(r repo.ProjectAccessRequest) *iamv1.AccessRequest {
	requester := rbac.Principal{Type: r.RequesterPrincipalType, ID: r.RequesterPrincipalID}
	accessRequest := &iamv1.AccessRequest{
		AccessRequestId: r.ID,
		ProjectId:       r.ProjectID,
		Requester:       principalpb.ToProto(requester),
		RequestedRoleId: r.RequestedRoleID,
		Status:          accessRequestStatusToProto(r.Status),
		Reason:          r.Reason,
		CreateTime:      timestamppb.New(r.CreatedAt),
	}
	if r.DecidedBy != nil {
		accessRequest.DecidedBy = *r.DecidedBy
	}
	if r.DecidedAt != nil {
		accessRequest.DecideTime = timestamppb.New(*r.DecidedAt)
	}
	return accessRequest
}
