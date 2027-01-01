package admin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

// fakeServiceAccountService is an in-memory double for the subset of
// *admin.ServiceAccountService the Connect handler needs.
type fakeServiceAccountService struct {
	err error

	createAccount repo.ServiceAccount
	createClient  string
	createSecret  string
	gotCreateProj string
	gotCreateName string

	gotCreateWithoutCredsProj string
	gotCreateWithoutCredsName string
	gotCreateLabels           map[string]string

	getAccount repo.ServiceAccount
	gotGetID   string

	listResult    []repo.ServiceAccount
	listNextToken string
	gotListProj   string

	gotDeleteID string

	rotateClientID string
	rotateSecret   string
	gotRotateID    string
}

func (f *fakeServiceAccountService) Create(_ context.Context, projectID, name string) (repo.ServiceAccount, string, string, error) {
	f.gotCreateProj, f.gotCreateName = projectID, name
	if f.err != nil {
		return repo.ServiceAccount{}, "", "", f.err
	}
	return f.createAccount, f.createClient, f.createSecret, nil
}

func (f *fakeServiceAccountService) CreateWithoutCredentials(_ context.Context, projectID, name string, labels map[string]string) (repo.ServiceAccount, error) {
	f.gotCreateLabels = labels
	f.gotCreateWithoutCredsProj, f.gotCreateWithoutCredsName = projectID, name
	if f.err != nil {
		return repo.ServiceAccount{}, f.err
	}
	return f.createAccount, nil
}

func (f *fakeServiceAccountService) Get(_ context.Context, id string) (repo.ServiceAccount, error) {
	f.gotGetID = id
	if f.err != nil {
		return repo.ServiceAccount{}, f.err
	}
	return f.getAccount, nil
}

func (f *fakeServiceAccountService) List(_ context.Context, projectID string, _ int, _ string) ([]repo.ServiceAccount, string, error) {
	f.gotListProj = projectID
	if f.err != nil {
		return nil, "", f.err
	}
	return f.listResult, f.listNextToken, nil
}

func (f *fakeServiceAccountService) Delete(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.err
}

func (f *fakeServiceAccountService) RotateKey(_ context.Context, id string) (string, string, error) {
	f.gotRotateID = id
	if f.err != nil {
		return "", "", f.err
	}
	return f.rotateClientID, f.rotateSecret, nil
}

func newServiceAccountTestServer(svc *fakeServiceAccountService, authz *fakePermissionChecker) *admin.Server {
	return admin.NewServer(nil, svc, nil, nil, nil, nil, nil, nil, authz)
}

func TestServer_CreateServiceAccount_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{
		createAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1", Name: "deployer", CreatedAt: time.Unix(1, 0)},
		createClient:  "client-1",
		createSecret:  "secret-1",
	}
	authz := newAllowAllPermissionChecker()
	s := newServiceAccountTestServer(svc, authz)

	// Act
	resp, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateServiceAccountRequest{ProjectId: "proj-1", Name: "deployer"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if svc.gotCreateProj != "proj-1" || svc.gotCreateName != "deployer" {
		t.Fatalf("Create called with (%q, %q), want (proj-1, deployer)", svc.gotCreateProj, svc.gotCreateName)
	}
	if resp.GetServiceAccount().GetServiceAccountId() != "sa-1" || resp.GetClientId() != "client-1" || resp.GetClientSecret() != "secret-1" {
		t.Fatalf("resp = %+v, want sa-1/client-1/secret-1", resp)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionServiceAccountCreate {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionServiceAccountCreate)
	}
}

func TestServer_CreateServiceAccount_SkipClientCredentialsCreatesAnAccountWithoutAClient(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{
		createAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1", Name: "wi-only", CreatedAt: time.Unix(1, 0)},
		createClient:  "must-not-be-returned",
		createSecret:  "must-not-be-returned",
	}
	authz := newAllowAllPermissionChecker()
	s := newServiceAccountTestServer(svc, authz)

	// Act
	resp, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateServiceAccountRequest{ProjectId: "proj-1", Name: "wi-only", SkipClientCredentials: true})))

	// Assert
	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if svc.gotCreateProj != "" {
		t.Fatalf("expected the credential-issuing Create not to be called, but project_id was %q", svc.gotCreateProj)
	}
	if svc.gotCreateWithoutCredsProj != "proj-1" || svc.gotCreateWithoutCredsName != "wi-only" {
		t.Fatalf("CreateWithoutCredentials called with (%q, %q), want (proj-1, wi-only)", svc.gotCreateWithoutCredsProj, svc.gotCreateWithoutCredsName)
	}
	if resp.GetServiceAccount().GetServiceAccountId() != "sa-1" || resp.GetClientId() != "" || resp.GetClientSecret() != "" {
		t.Fatalf("resp = %+v, want sa-1 with empty client_id/client_secret", resp)
	}
	if authz.GotPermissionKey != admin.PermissionServiceAccountCreate {
		t.Fatalf("CheckPermission key = %q, want %s", authz.GotPermissionKey, admin.PermissionServiceAccountCreate)
	}
}

func TestServer_RotateServiceAccountKey_MapsMissingClientCredentialsToFailedPrecondition(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{err: admin.ErrNoClientCredentials, getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	s := newServiceAccountTestServer(svc, newAllowAllPermissionChecker())

	// Act
	_, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
}

func TestServer_CreateServiceAccount_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{}
	s := newServiceAccountTestServer(svc, newDenyAllPermissionChecker())

	// Act
	_, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.CreateServiceAccountRequest{ProjectId: "proj-1", Name: "deployer"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if svc.gotCreateProj != "" {
		t.Fatalf("expected Create not to be called, but project_id was %q", svc.gotCreateProj)
	}
}

func TestServer_GetServiceAccount_MapsNotFoundToConnectCodeNotFound(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{err: repo.ErrNotFound}
	s := newServiceAccountTestServer(svc, newAllowAllPermissionChecker())

	// Act
	_, err := s.GetServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetServiceAccountRequest{ServiceAccountId: "missing"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeNotFound {
		t.Fatalf("err = %v, want a connect.Error with CodeNotFound", err)
	}
	if svc.gotGetID != "missing" {
		t.Fatalf("Get called with %q, want missing", svc.gotGetID)
	}
}

func TestServer_GetServiceAccount_ChecksReadPermissionAgainstTheAccountsProject(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newServiceAccountTestServer(svc, authz)

	// Act
	resp, err := s.GetServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetServiceAccountRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("GetServiceAccount: %v", err)
	}
	if resp.GetServiceAccountId() != "sa-1" {
		t.Fatalf("resp.Id = %q, want sa-1", resp.GetServiceAccountId())
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionServiceAccountRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionServiceAccountRead)
	}
}

func TestServer_GetServiceAccount_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	s := newServiceAccountTestServer(svc, newDenyAllPermissionChecker())

	// Act
	_, err := s.GetServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.GetServiceAccountRequest{ServiceAccountId: "sa-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestServer_ListServiceAccounts_TranslatesProjectScope(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{
		listResult:    []repo.ServiceAccount{{ID: "sa-1"}, {ID: "sa-2"}},
		listNextToken: "next",
	}
	authz := newAllowAllPermissionChecker()
	s := newServiceAccountTestServer(svc, authz)

	// Act
	resp, err := s.ListServiceAccounts(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListServiceAccountsRequest{ProjectId: "proj-1"})))

	// Assert
	if err != nil {
		t.Fatalf("ListServiceAccounts: %v", err)
	}
	if svc.gotListProj != "proj-1" {
		t.Fatalf("List called with project %q, want proj-1", svc.gotListProj)
	}
	if len(resp.GetServiceAccounts()) != 2 || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 2 accounts and next_page_token=next", resp)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionServiceAccountRead {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionServiceAccountRead)
	}
}

func TestServer_ListServiceAccounts_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{listResult: []repo.ServiceAccount{{ID: "sa-1"}}}
	s := newServiceAccountTestServer(svc, newDenyAllPermissionChecker())

	// Act
	_, err := s.ListServiceAccounts(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.ListServiceAccountsRequest{ProjectId: "proj-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestServer_DeleteServiceAccount_TranslatesRequest(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	authz := newAllowAllPermissionChecker()
	s := newServiceAccountTestServer(svc, authz)

	// Act
	_, err := s.DeleteServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteServiceAccountRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("DeleteServiceAccount: %v", err)
	}
	if svc.gotDeleteID != "sa-1" {
		t.Fatalf("Delete called with %q, want sa-1", svc.gotDeleteID)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionServiceAccountDelete {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionServiceAccountDelete)
	}
}

func TestServer_DeleteServiceAccount_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	s := newServiceAccountTestServer(svc, newDenyAllPermissionChecker())

	// Act
	_, err := s.DeleteServiceAccount(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.DeleteServiceAccountRequest{ServiceAccountId: "sa-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if svc.gotDeleteID != "" {
		t.Fatalf("expected Delete not to be called, but it was called with %q", svc.gotDeleteID)
	}
}

func TestServer_RotateServiceAccountKey_TranslatesResponse(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}, rotateClientID: "client-1", rotateSecret: "new-secret"}
	authz := newAllowAllPermissionChecker()
	s := newServiceAccountTestServer(svc, authz)

	// Act
	resp, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RotateServiceAccountKey: %v", err)
	}
	if svc.gotRotateID != "sa-1" {
		t.Fatalf("RotateKey called with %q, want sa-1", svc.gotRotateID)
	}
	if resp.GetClientId() != "client-1" || resp.GetClientSecret() != "new-secret" {
		t.Fatalf("resp = %+v, want client-1/new-secret", resp)
	}
	if authz.GotProjectID != "proj-1" || authz.GotPermissionKey != admin.PermissionServiceAccountRotateKey {
		t.Fatalf("CheckPermission called with project=%q key=%q, want proj-1/%s", authz.GotProjectID, authz.GotPermissionKey, admin.PermissionServiceAccountRotateKey)
	}
}

func TestServer_RotateServiceAccountKey_DeniesWhenCheckPermissionDisallows(t *testing.T) {
	// Arrange
	svc := &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1"}}
	s := newServiceAccountTestServer(svc, newDenyAllPermissionChecker())

	// Act
	_, err := s.RotateServiceAccountKey(connecttest.WithRequest(t, context.Background(), withCallerHeaders(&iamv1.RotateServiceAccountKeyRequest{ServiceAccountId: "sa-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if svc.gotRotateID != "" {
		t.Fatalf("expected RotateKey not to be called, but it was called with %q", svc.gotRotateID)
	}
}

// An MCP caller is authorised like any other: the IAM permission decides.
func TestServer_CreateServiceAccount_ThroughMCPIssuesAClientSecretLikeAnyCaller(t *testing.T) {
	svc := &fakeServiceAccountService{}
	s := newServiceAccountTestServer(svc, newAllowAllPermissionChecker())
	req := withCallerHeaders(&iamv1.CreateServiceAccountRequest{ProjectId: "proj-1", Name: "deployer"})

	_, err := s.CreateServiceAccount(connecttest.WithRequest(t, context.Background(), req))

	if err != nil {
		t.Fatalf("CreateServiceAccount: %v", err)
	}
	if svc.gotCreateName != "deployer" {
		t.Fatalf("created %q, want deployer", svc.gotCreateName)
	}
}
