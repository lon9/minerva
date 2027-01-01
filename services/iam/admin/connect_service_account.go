package admin

import (
	"context"

	connect "connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/managedlabel"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

func (s *Server) CreateServiceAccount(ctx context.Context, req *iamv1.CreateServiceAccountRequest) (_ *iamv1.CreateServiceAccountResponse, err error) {
	// The client secret is never recorded: metadata carries the name only.
	rec := auditRecord{action: auditActionServiceAccountCreate, resourceType: auditResourceServiceAccount, projectID: req.GetProjectId(), metadata: nameMetadata(req.GetName())}
	defer s.settleAudit(ctx, &rec, &err)
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionServiceAccountCreate); err != nil {
		return nil, err
	}
	if err := managedlabel.Validate(req.GetLabels()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	// Labels mark an account a manifest declares, which never holds static
	// credentials (ADR-0180).
	if len(req.GetLabels()) > 0 && !req.GetSkipClientCredentials() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "labels are accepted only with skip_client_credentials")
	}
	if req.GetSkipClientCredentials() {
		account, err := s.serviceAccounts.CreateWithoutCredentials(ctx, req.GetProjectId(), req.GetName(), req.GetLabels())
		if err != nil {
			return nil, s.connectError(ctx, err)
		}
		rec.resourceID = account.ID
		return &iamv1.CreateServiceAccountResponse{ServiceAccount: serviceAccountToProto(account)}, nil
	}
	account, clientID, clientSecret, err := s.serviceAccounts.Create(ctx, req.GetProjectId(), req.GetName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = account.ID
	return &iamv1.CreateServiceAccountResponse{
		ServiceAccount: serviceAccountToProto(account),
		ClientId:       clientID,
		ClientSecret:   clientSecret,
	}, nil
}

func (s *Server) GetServiceAccount(ctx context.Context, req *iamv1.GetServiceAccountRequest) (*iamv1.ServiceAccount, error) {
	account, err := s.serviceAccounts.Get(ctx, req.GetServiceAccountId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	if err := s.requirePermission(ctx, account.ProjectID, PermissionServiceAccountRead); err != nil {
		return nil, err
	}
	return serviceAccountToProto(account), nil
}

func (s *Server) ListServiceAccounts(ctx context.Context, req *iamv1.ListServiceAccountsRequest) (*iamv1.ListServiceAccountsResponse, error) {
	if err := s.requirePermission(ctx, req.GetProjectId(), PermissionServiceAccountRead); err != nil {
		return nil, err
	}
	accounts, nextPageToken, err := s.serviceAccounts.List(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoAccounts := make([]*iamv1.ServiceAccount, len(accounts))
	for i, a := range accounts {
		protoAccounts[i] = serviceAccountToProto(a)
	}
	return &iamv1.ListServiceAccountsResponse{ServiceAccounts: protoAccounts, NextPageToken: nextPageToken}, nil
}

func (s *Server) DeleteServiceAccount(ctx context.Context, req *iamv1.DeleteServiceAccountRequest) (_ *iamv1.DeleteServiceAccountResponse, err error) {
	rec := auditRecord{action: auditActionServiceAccountDelete, resourceType: auditResourceServiceAccount}
	defer s.settleAudit(ctx, &rec, &err)
	account, err := s.requireServiceAccountPermission(ctx, req.GetServiceAccountId(), PermissionServiceAccountDelete, &rec)
	rec.metadata = nameMetadata(account.Name) // the name of what was deleted, even when the call is refused
	if err != nil {
		return nil, err
	}
	if err := s.serviceAccounts.Delete(ctx, req.GetServiceAccountId()); err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordServiceAccountDeletedEvent(ctx, account.ProjectID)
	return &iamv1.DeleteServiceAccountResponse{}, nil
}

func (s *Server) RotateServiceAccountKey(ctx context.Context, req *iamv1.RotateServiceAccountKeyRequest) (_ *iamv1.RotateServiceAccountKeyResponse, err error) {
	// The new secret is never recorded, and neither is the client ID: the event
	// says only that the key was rotated.
	rec := auditRecord{action: auditActionServiceAccountRotateKey, resourceType: auditResourceServiceAccount}
	defer s.settleAudit(ctx, &rec, &err)
	account, err := s.requireServiceAccountPermission(ctx, req.GetServiceAccountId(), PermissionServiceAccountRotateKey, &rec)
	if err != nil {
		return nil, err
	}
	if err := s.requireCallerHoldsServiceAccount(ctx, account.ProjectID, account.ID, "rotate the key of this service account"); err != nil {
		return nil, err
	}
	clientID, clientSecret, err := s.serviceAccounts.RotateKey(ctx, req.GetServiceAccountId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	s.recordServiceAccountKeyRotatedEvent(ctx, account.ProjectID)
	return &iamv1.RotateServiceAccountKeyResponse{ClientId: clientID, ClientSecret: clientSecret}, nil
}

// requireServiceAccountPermission resolves id's owning project via the
// existing GetServiceAccount lookup and authorizes the call against it. It
// returns the account it found, even when the permission check then refuses
// (the zero account when there was none), and fills in rec's project and
// resource ID, so that a refusal or a failure after this point is still
// recorded against the right project.
func (s *Server) requireServiceAccountPermission(ctx context.Context, id, permissionKey string, rec *auditRecord) (repo.ServiceAccount, error) {
	account, err := s.serviceAccounts.Get(ctx, id)
	if err != nil {
		return repo.ServiceAccount{}, s.connectError(ctx, err)
	}
	rec.projectID, rec.resourceID = account.ProjectID, account.ID
	return account, s.requirePermission(ctx, account.ProjectID, permissionKey)
}

func serviceAccountToProto(a repo.ServiceAccount) *iamv1.ServiceAccount {
	return &iamv1.ServiceAccount{
		ServiceAccountId: a.ID,
		ProjectId:        a.ProjectID,
		Name:             a.Name,
		CreateTime:       timestamppb.New(a.CreatedAt),
		Labels:           a.Labels,
	}
}
