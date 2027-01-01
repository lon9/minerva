package admin

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// platformAccounts is the subset of *ServiceAccountService PlatformServer's
// bootstrap RPCs need - the union of CreateInternalServiceAccount's and
// RotateServiceAccountSecret's own narrow interfaces
// (internal_service_account.go), kept as one field since PlatformServer's
// RPCs all target the same underlying ServiceAccount store.
type platformAccounts interface {
	List(ctx context.Context, projectID string, pageSize int, pageToken string) ([]repo.ServiceAccount, string, error)
	Create(ctx context.Context, projectID, name string) (repo.ServiceAccount, string, string, error)
	RotateKey(ctx context.Context, id string) (clientID, newSecret string, err error)
}

func (s *PlatformServer) RotateServiceAccountSecret(ctx context.Context, req *iamv1.RotateServiceAccountSecretRequest) (_ *iamv1.RotateServiceAccountSecretResponse, err error) {
	rec := s.platformScopeRecord(auditActionInternalServiceAccountRotateSec, auditResourceServiceAccount, req.GetServiceAccountId())
	defer s.settleAudit(ctx, &rec, &err)
	if _, err := s.requireOperator(ctx); err != nil {
		return nil, err
	}
	result, err := RotateServiceAccountSecret(ctx, s.accounts, req.GetServiceAccountId())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	return &iamv1.RotateServiceAccountSecretResponse{
		HydraClientId: result.HydraClientID,
		ClientSecret:  result.ClientSecret,
	}, nil
}

// CreateInternalServiceAccount idempotently creates (or finds) a
// caller-named ServiceAccount under the fixed internal Project (ADR-0025
// Decision 1, ADR-0026) - so any internal system service (Project Service,
// Audit Log Service, ...) can get its own ServiceAccount from the Operator
// Console without cmd/iam-admin CLI access. Trusting the returned
// ServiceAccount is a separate, later step via RegisterTrustedSystemService.
func (s *PlatformServer) CreateInternalServiceAccount(ctx context.Context, req *iamv1.CreateInternalServiceAccountRequest) (_ *iamv1.CreateInternalServiceAccountResponse, err error) {
	rec := s.platformScopeRecord(auditActionInternalServiceAccountCreate, auditResourceServiceAccount, "")
	rec.metadata = internalServiceAccountMetadata(req.GetName(), nil)
	defer s.settleAudit(ctx, &rec, &err)
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if req.GetName() == "" {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "admin: create internal service account: name must not be empty")
	}
	result, err := CreateInternalServiceAccount(ctx, s.accounts, s.internalServiceAccountProjectID, req.GetName())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	rec.resourceID = result.ServiceAccount.ID
	rec.metadata = internalServiceAccountMetadata(req.GetName(), &result.AlreadyExisted)
	hydraClientID := ""
	if result.ServiceAccount.HydraClientID != nil {
		hydraClientID = *result.ServiceAccount.HydraClientID
	}
	return &iamv1.CreateInternalServiceAccountResponse{
		ServiceAccount: serviceAccountToProto(result.ServiceAccount),
		ClientSecret:   result.ClientSecret,
		AlreadyExisted: result.AlreadyExisted,
		HydraClientId:  hydraClientID,
	}, nil
}

// ListInternalServiceAccounts lists ServiceAccounts under the fixed internal
// Project (ADR-0025 Decision 1) - the Operator Console-side candidate list
// for RegisterTrustedSystemService, since IamAdminService.ListServiceAccounts
// is CheckPermission-gated and nobody holds a RoleBinding on the internal
// Project by design (that guarantee is the whole point of ADR-0025).
func (s *PlatformServer) ListInternalServiceAccounts(ctx context.Context, req *iamv1.ListInternalServiceAccountsRequest) (*iamv1.ListInternalServiceAccountsResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	accounts, nextPageToken, err := s.accounts.List(ctx, s.internalServiceAccountProjectID, int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoAccounts := make([]*iamv1.ServiceAccount, len(accounts))
	for i, a := range accounts {
		protoAccounts[i] = serviceAccountToProto(a)
	}
	return &iamv1.ListInternalServiceAccountsResponse{ServiceAccounts: protoAccounts, NextPageToken: nextPageToken}, nil
}

// ListProjectServiceAccounts lists ServiceAccounts under an arbitrary
// project_id supplied by the caller - unlike ListInternalServiceAccounts,
// which is fixed to the internal Project. This is the Operator Console-side
// candidate list for sending a notification directly to a tenant Project's
// ServiceAccount: requireOperatorOrTrustedSystemService gates it, the same "Operator reads
// across every tenant without holding a RoleBinding there" pattern
// ADR-0023 established for access requests.
func (s *PlatformServer) ListProjectServiceAccounts(ctx context.Context, req *iamv1.ListProjectServiceAccountsRequest) (*iamv1.ListProjectServiceAccountsResponse, error) {
	if err := s.requireOperatorOrTrustedSystemService(ctx); err != nil {
		return nil, err
	}
	if req.GetProjectId() == "" {
		return nil, connect.Errorf(connect.CodeInvalidArgument, "admin: list project service accounts: project_id must not be empty")
	}
	accounts, nextPageToken, err := s.accounts.List(ctx, req.GetProjectId(), int(req.GetPageSize()), req.GetPageToken())
	if err != nil {
		return nil, s.connectError(ctx, err)
	}
	protoAccounts := make([]*iamv1.ServiceAccount, len(accounts))
	for i, a := range accounts {
		protoAccounts[i] = serviceAccountToProto(a)
	}
	return &iamv1.ListProjectServiceAccountsResponse{ServiceAccounts: protoAccounts, NextPageToken: nextPageToken}, nil
}
