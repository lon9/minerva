package admin_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakePlatformAccounts is an in-memory double satisfying every
// *admin.ServiceAccountService method admin.PlatformServer's bootstrap RPCs
// need: List/Create (admin.CreateInternalServiceAccount), RotateKey
// (admin.RotateServiceAccountSecret).
type fakePlatformAccounts struct {
	listAccounts      []repo.ServiceAccount
	listNextPageToken string
	listErr           error
	gotListProjectID  string

	createAccount      repo.ServiceAccount
	createSecret       string
	createErr          error
	gotCreateProjectID string
	gotCreateName      string

	rotateClientID string
	rotateSecret   string
	rotateErr      error
	gotRotateID    string
}

func (f *fakePlatformAccounts) List(_ context.Context, projectID string, _ int, _ string) ([]repo.ServiceAccount, string, error) {
	f.gotListProjectID = projectID
	return f.listAccounts, f.listNextPageToken, f.listErr
}

func (f *fakePlatformAccounts) Create(_ context.Context, projectID, name string) (repo.ServiceAccount, string, string, error) {
	f.gotCreateProjectID = projectID
	f.gotCreateName = name
	if f.createErr != nil {
		return repo.ServiceAccount{}, "", "", f.createErr
	}
	return f.createAccount, "", f.createSecret, nil
}

func (f *fakePlatformAccounts) RotateKey(_ context.Context, id string) (string, string, error) {
	f.gotRotateID = id
	if f.rotateErr != nil {
		return "", "", f.rotateErr
	}
	return f.rotateClientID, f.rotateSecret, nil
}

const platformTestPlaceholderProjectID = "00000000-0000-0000-0000-000000000000"

// newPlatformTestServer wires a PlatformServer for RPCs that require an
// Operator (ADR-0024: RegisterPermission/RegisterPredefinedRole/
// SeedIAMPermissions/CreateInternalServiceAccount/RotateServiceAccountSecret).
// Whether a call is allowed is decided by the caller's headers
// (withOperatorCallerHeaders vs withNonOperatorCallerHeaders, ADR-0049), not
// by the server's wiring.
func newPlatformTestServer(catalog *fakeCatalogService, permissions *fakePermissionCatalogReader, accounts *fakePlatformAccounts) *admin.PlatformServer {
	return admin.NewPlatformServer(catalog, permissions, accounts, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{})
}

// fakePlatformTrustedSystemServices is an in-memory double for the subset of
// *admin.TrustedSystemServiceService PlatformServer's trusted system service
// registry RPCs and requireTrustedSystemService guard need (ADR-0025).
// setNotifyCall records one SetOperatorNotificationRecipient call.
type setNotifyCall struct {
	serviceAccountID string
	receives         bool
}

type fakePlatformTrustedSystemServices struct {
	setNotifyErr                error
	gotSetNotify                *setNotifyCall
	registerErr                 error
	gotRegisterSA               string
	gotRegisterGranter          string
	gotRegisterServiceName      string
	gotRegisterOperatorEndpoint string
	gotRegisterServiceGroup     string

	revokeErr error
	gotRevoke string

	listResult []repo.TrustedSystemService
	listToken  string
	listErr    error

	gotGetByServiceName    string
	getByServiceNameErr    error
	getByServiceNameResult repo.TrustedSystemService

	// byServiceAccountID backs GetByServiceAccountID (the caller's registry row).
	byServiceAccountID map[string]repo.TrustedSystemService
	// grantableRoles backs GrantableRoles, keyed by service_name.
	grantableRoles    map[string][]string
	grantableRolesErr error

	gotSetLifecycleName string
	gotSetLifecycle     repo.ServiceLifecycle
	setLifecycleErr     error
	lifecycles          []repo.RegisteredService
	listLifecyclesErr   error
}

func (f *fakePlatformTrustedSystemServices) SetLifecycle(_ context.Context, serviceName string, lifecycle repo.ServiceLifecycle) error {
	f.gotSetLifecycleName = serviceName
	f.gotSetLifecycle = lifecycle
	return f.setLifecycleErr
}

func (f *fakePlatformTrustedSystemServices) ListLifecycles(context.Context) ([]repo.RegisteredService, error) {
	return f.lifecycles, f.listLifecyclesErr
}

func (f *fakePlatformTrustedSystemServices) Register(_ context.Context, serviceAccountID, grantedBy, serviceName, operatorEndpoint, serviceGroup string) error {
	f.gotRegisterServiceGroup = serviceGroup
	f.gotRegisterSA = serviceAccountID
	f.gotRegisterGranter = grantedBy
	f.gotRegisterServiceName = serviceName
	f.gotRegisterOperatorEndpoint = operatorEndpoint
	return f.registerErr
}

func (f *fakePlatformTrustedSystemServices) GetByServiceAccountID(_ context.Context, serviceAccountID string) (repo.TrustedSystemService, error) {
	row, ok := f.byServiceAccountID[serviceAccountID]
	if !ok {
		return repo.TrustedSystemService{}, repo.ErrNotFound
	}
	return row, nil
}

func (f *fakePlatformTrustedSystemServices) GrantableRoles(_ context.Context, serviceName string) ([]string, error) {
	if f.grantableRolesErr != nil {
		return nil, f.grantableRolesErr
	}
	roles, ok := f.grantableRoles[serviceName]
	if !ok {
		return nil, repo.ErrNotFound
	}
	return roles, nil
}

func (f *fakePlatformTrustedSystemServices) SetOperatorNotificationRecipient(_ context.Context, serviceAccountID string, receives bool) error {
	f.gotSetNotify = &setNotifyCall{serviceAccountID: serviceAccountID, receives: receives}
	return f.setNotifyErr
}

func (f *fakePlatformTrustedSystemServices) Revoke(_ context.Context, serviceAccountID string) error {
	f.gotRevoke = serviceAccountID
	return f.revokeErr
}

func (f *fakePlatformTrustedSystemServices) List(_ context.Context, _ int, _ string) ([]repo.TrustedSystemService, string, error) {
	return f.listResult, f.listToken, f.listErr
}

func (f *fakePlatformTrustedSystemServices) GetByServiceName(_ context.Context, serviceName string) (repo.TrustedSystemService, error) {
	f.gotGetByServiceName = serviceName
	if f.getByServiceNameErr != nil {
		return repo.TrustedSystemService{}, f.getByServiceNameErr
	}
	return f.getByServiceNameResult, nil
}

// fakePlatformRoleBindingCreator is an in-memory double for the subset of
// *admin.RoleBindingService GrantProjectAdminRole/GrantRoleToServiceGroup
// (Create) and ListRoleBindings (List, Notification Service Phase 4) need.
type fakePlatformRoleBindingCreator struct {
	err          error
	createID     string
	gotCreateArg rbac.RoleBinding

	listResult       []repo.RoleBinding
	listToken        string
	listErr          error
	gotListProjectID string
}

func (f *fakePlatformRoleBindingCreator) Create(_ context.Context, binding rbac.RoleBinding) (string, error) {
	f.gotCreateArg = binding
	if f.err != nil {
		return "", f.err
	}
	return f.createID, nil
}

func (f *fakePlatformRoleBindingCreator) List(_ context.Context, projectID string, _ int, _ string) ([]repo.RoleBinding, string, error) {
	f.gotListProjectID = projectID
	return f.listResult, f.listToken, f.listErr
}

// fakePlatformServiceGroups is an in-memory double for the subset of
// *admin.ServiceGroupService GrantRoleToServiceGroup needs (ADR-0098).
type fakePlatformServiceGroups struct {
	gotEnsureService string
	ensureErr        error

	joined, left []string // "<service>/<serviceAccountID>"
	memberErr    error
}

func (f *fakePlatformServiceGroups) Join(_ context.Context, service, serviceAccountID string) error {
	f.joined = append(f.joined, service+"/"+serviceAccountID)
	return f.memberErr
}

func (f *fakePlatformServiceGroups) Leave(_ context.Context, service, serviceAccountID string) error {
	f.left = append(f.left, service+"/"+serviceAccountID)
	return f.memberErr
}

func (f *fakePlatformServiceGroups) Ensure(_ context.Context, service string) (string, error) {
	f.gotEnsureService = service
	if f.ensureErr != nil {
		return "", f.ensureErr
	}
	return "group-" + service + "-controllers", nil
}

// withServiceAccountCallerHeaders is a service account with no platform
// status - the shape of a tenant's ServiceAccount.
func withServiceAccountCallerHeaders[T any](req *T, serviceAccountID string) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, serviceAccountID)
	return req
}

// withTrustedServiceCallerHeaders is a service account carrying the
// trusted_system_service claim (ADR-0049).
func withTrustedServiceCallerHeaders[T any](req *T, serviceAccountID string) *T {
	withServiceAccountCallerHeaders(req, serviceAccountID)
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

// fakePlatformOperatorGuard is an in-memory double for the subset of
// *admin.PlatformOperatorService PlatformServer's Operator management RPCs
// need.
type fakePlatformOperatorGuard struct {
	grantErr   error
	gotGrant   string
	revokeErr  error
	gotRevoke  string
	listResult []string
	listToken  string
	listErr    error
}

func (f *fakePlatformOperatorGuard) Grant(_ context.Context, userID string) error {
	f.gotGrant = userID
	return f.grantErr
}

func (f *fakePlatformOperatorGuard) Revoke(_ context.Context, userID string) error {
	f.gotRevoke = userID
	return f.revokeErr
}

func (f *fakePlatformOperatorGuard) List(_ context.Context, _ int, _ string) ([]string, string, error) {
	return f.listResult, f.listToken, f.listErr
}

func newOperatorTestServer(operators *fakePlatformOperatorGuard, requests *fakeAccessRequestService) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, requests, operators, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{})
}

// withOperatorCallerHeaders is a user carrying the is_operator claim
// (ADR-0049).
func withOperatorCallerHeaders[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "operator-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

// withNonOperatorCallerHeaders is a user without the is_operator claim.
func withNonOperatorCallerHeaders[T any](req *T) *T {
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "operator-1")
	return req
}

func TestPlatformServer_RequireOperator_RejectsMissingPrincipalHeaderAsUnauthenticated(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.WhoAmI(connecttest.WithRequest(t, context.Background(), &iamv1.WhoAmIRequest{}))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want a connect.Error with CodeUnauthenticated", err)
	}
}

func TestPlatformServer_WhoAmI_ReportsCallerIdentityAndOperatorStatusWithoutRequiringOperator(t *testing.T) {
	// Arrange: WhoAmI must be callable by a non-operator too (Operator
	// Console's login gate/UI display control needs to learn "you are not
	// an operator", not just get denied outright).
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	resp, err := s.WhoAmI(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.WhoAmIRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	if resp.GetUserId() != "operator-1" || resp.GetIsOperator() {
		t.Fatalf("resp = %+v, want user_id=operator-1 is_operator=false", resp)
	}
}

func TestPlatformServer_WhoAmI_ReportsTrueForARegisteredOperator(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	resp, err := s.WhoAmI(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.WhoAmIRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("WhoAmI: %v", err)
	}
	if !resp.GetIsOperator() {
		t.Fatalf("resp.IsOperator = false, want true")
	}
}

func TestPlatformServer_CreateAccessRequest_DeniesNonOperatorsAndResolvesRequesterFromHeader(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{createResult: repo.ProjectAccessRequest{ID: "req-1", ProjectID: "proj-1"}}
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, requests)
	req := withOperatorCallerHeaders(&iamv1.CreateAccessRequestRequest{ProjectId: "proj-1", RequestedRoleId: "role-1", Reason: "need access"})

	// Act
	resp, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("CreateAccessRequest: %v", err)
	}
	wantRequester := rbac.Principal{Type: rbac.PrincipalUser, ID: "operator-1"}
	if requests.gotCreateRequester != wantRequester || requests.gotCreateProjectID != "proj-1" || requests.gotCreateRoleID != "role-1" {
		t.Fatalf("Create called with requester=%+v project=%q role=%q, want %+v/proj-1/role-1", requests.gotCreateRequester, requests.gotCreateProjectID, requests.gotCreateRoleID, wantRequester)
	}
	if resp.GetAccessRequestId() != "req-1" {
		t.Fatalf("resp = %+v, want id=req-1", resp)
	}
}

func TestPlatformServer_CreateAccessRequest_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{}
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, requests)
	req := withNonOperatorCallerHeaders(&iamv1.CreateAccessRequestRequest{ProjectId: "proj-1", RequestedRoleId: "role-1"})

	// Act
	_, err := s.CreateAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if requests.gotCreateProjectID != "" {
		t.Fatalf("expected Create not to be called, but project_id was %q", requests.gotCreateProjectID)
	}
}

func TestPlatformServer_WithdrawAccessRequest_ResolvesRequesterFromHeaderAndRequiresOperator(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{withdrawResult: repo.ProjectAccessRequest{ID: "req-1", Status: repo.ProjectAccessRequestStatusWithdrawn}}
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, requests)
	req := withOperatorCallerHeaders(&iamv1.WithdrawAccessRequestRequest{AccessRequestId: "req-1"})

	// Act
	resp, err := s.WithdrawAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("WithdrawAccessRequest: %v", err)
	}
	if requests.gotWithdrawID != "req-1" || requests.gotWithdrawRequester != "operator-1" {
		t.Fatalf("Withdraw called with id=%q requester=%q, want req-1/operator-1", requests.gotWithdrawID, requests.gotWithdrawRequester)
	}
	if resp.GetStatus() != iamv1.AccessRequestStatus_ACCESS_REQUEST_STATUS_WITHDRAWN {
		t.Fatalf("resp.Status = %v, want WITHDRAWN", resp.GetStatus())
	}
}

func TestPlatformServer_WithdrawAccessRequest_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{}
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, requests)
	req := withNonOperatorCallerHeaders(&iamv1.WithdrawAccessRequestRequest{AccessRequestId: "req-1"})

	// Act
	_, err := s.WithdrawAccessRequest(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if requests.gotWithdrawID != "" {
		t.Fatalf("expected Withdraw not to be called, but id was %q", requests.gotWithdrawID)
	}
}

func TestPlatformServer_ListAccessRequests_RequiresOperatorAndOmitsProjectScope(t *testing.T) {
	// Arrange: the operator-wide ListAccessRequests takes no project_id -
	// distinct from IamAdminService.ListAccessRequests's project-scoped RPC.
	requests := &fakeAccessRequestService{
		listForOperatorsResult: []repo.ProjectAccessRequest{{ID: "req-1", ProjectID: "proj-1"}},
		listForOperatorsToken:  "next-token",
	}
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, requests)

	// Act
	resp, err := s.ListAccessRequests(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListPlatformAccessRequestsRequest{PageSize: 10, PageToken: "cur"})))

	// Assert
	if err != nil {
		t.Fatalf("ListAccessRequests: %v", err)
	}
	if requests.gotListForOperatorsPageSize != 10 || requests.gotListForOperatorsPageToken != "cur" {
		t.Fatalf("ListForOperators called with pageSize=%d pageToken=%q, want 10/cur", requests.gotListForOperatorsPageSize, requests.gotListForOperatorsPageToken)
	}
	if len(resp.GetAccessRequests()) != 1 || resp.GetNextPageToken() != "next-token" {
		t.Fatalf("resp = %+v, want 1 access request and next_page_token=next-token", resp)
	}
}

func TestPlatformServer_ListAccessRequests_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	requests := &fakeAccessRequestService{listForOperatorsResult: []repo.ProjectAccessRequest{{ID: "req-1"}}}
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, requests)

	// Act
	_, err := s.ListAccessRequests(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListPlatformAccessRequestsRequest{})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestPlatformServer_GrantOperator_RequiresOperatorAndTranslatesRequest(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.GrantOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.GrantOperatorRequest{UserId: "user-2"})))

	// Assert
	if err != nil {
		t.Fatalf("GrantOperator: %v", err)
	}
	if operators.gotGrant != "user-2" {
		t.Fatalf("Grant called with %q, want user-2", operators.gotGrant)
	}
}

func TestPlatformServer_GrantOperator_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange: only an existing Operator may grant Operator status to
	// another user (ADR-0023 Decision 2).
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.GrantOperator(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.GrantOperatorRequest{UserId: "user-2"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if operators.gotGrant != "" {
		t.Fatalf("expected Grant not to be called, but it was called with %q", operators.gotGrant)
	}
}

func TestPlatformServer_RevokeOperator_RequiresOperatorAndTranslatesRequest(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.RevokeOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RevokeOperatorRequest{UserId: "user-2"})))

	// Assert
	if err != nil {
		t.Fatalf("RevokeOperator: %v", err)
	}
	if operators.gotRevoke != "user-2" {
		t.Fatalf("Revoke called with %q, want user-2", operators.gotRevoke)
	}
}

func TestPlatformServer_RevokeOperator_MapsLastOperatorErrorToFailedPrecondition(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{revokeErr: admin.ErrLastPlatformOperator}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.RevokeOperator(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RevokeOperatorRequest{UserId: "operator-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
}

func TestPlatformServer_ListOperators_RequiresOperatorAndTranslatesResponse(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{listResult: []string{"user-1", "user-2"}, listToken: "next"}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	resp, err := s.ListOperators(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListOperatorsRequest{PageSize: 10})))

	// Assert
	if err != nil {
		t.Fatalf("ListOperators: %v", err)
	}
	if len(resp.GetUserIds()) != 2 || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 2 user_ids and next_page_token=next", resp)
	}
}

func TestPlatformServer_ListOperators_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	operators := &fakePlatformOperatorGuard{}
	s := newOperatorTestServer(operators, &fakeAccessRequestService{})

	// Act
	_, err := s.ListOperators(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListOperatorsRequest{})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestPlatformServer_RegisterPermission_TranslatesRequest(t *testing.T) {
	// Arrange: mirrors IamAdminService's former RegisterPermission test -
	// this RPC moved to IamPlatformAdminService (ADR-0022) but the
	// translation behavior is unchanged.
	catalog := &fakeCatalogService{}
	s := newPlatformTestServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{})

	// Act
	_, err := s.RegisterPermission(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RegisterPermissionRequest{
		Service:       "application",
		PermissionKey: "application.deploy",
	})))

	// Assert
	if err != nil {
		t.Fatalf("RegisterPermission: %v", err)
	}
	if catalog.gotRegisterService != "application" || catalog.gotRegisterKey != "application.deploy" {
		t.Fatalf("RegisterPermission called with (%q, %q), want (application, application.deploy)", catalog.gotRegisterService, catalog.gotRegisterKey)
	}
}

func TestPlatformServer_RegisterPermission_PropagatesError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	catalog := &fakeCatalogService{err: wantErr}
	s := newPlatformTestServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{})

	// Act
	_, err := s.RegisterPermission(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RegisterPermissionRequest{
		Service:       "application",
		PermissionKey: "application.deploy",
	})))

	// Assert
	if err == nil {
		t.Fatal("RegisterPermission: want error, got nil")
	}
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInternal {
		t.Fatalf("err = %v, want a connect.CodeInternal error", err)
	}
}

func TestPlatformServer_RegisterPredefinedRole_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	permissions := rolePermissionCatalog()
	catalog := &fakeCatalogService{registeredRole: repo.Role{
		ID: "role-1", Type: "predefined", Name: "roles/application.viewer",
	}}
	s := newPlatformTestServer(catalog, permissions, &fakePlatformAccounts{})

	// Act
	resp, err := s.RegisterPredefinedRole(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RegisterPredefinedRoleRequest{
		Name:           "roles/application.viewer",
		PermissionKeys: []string{"application.view"},
	})))

	// Assert
	if err != nil {
		t.Fatalf("RegisterPredefinedRole: %v", err)
	}
	if catalog.gotPredefinedName != "roles/application.viewer" || len(catalog.gotPredefinedKeys) != 1 {
		t.Fatalf("RegisterPredefinedRole called with (%q, %v)", catalog.gotPredefinedName, catalog.gotPredefinedKeys)
	}
	if resp.GetRoleId() != "role-1" || resp.GetType() != iamv1.RoleType_ROLE_TYPE_PREDEFINED {
		t.Fatalf("resp = %+v, want role-1/PREDEFINED", resp)
	}
}

func TestPlatformServer_SeedIAMPermissions_RegistersIAMsOwnCatalogAndReturnsAdminRole(t *testing.T) {
	// Arrange: ADR-0029 - SeedIAMPermissions only ever registers IAM's own
	// PermissionSpecs (tier=admin); other services' catalogs are pulled
	// separately via InitializeServiceCatalog, so SeedIAMPermissionsRequest
	// being empty is no longer a "configured additional keys" concern.
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Type: "basic", Name: "strategos"}}
	s := newPlatformTestServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{})

	// Act
	resp, err := s.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.SeedIAMPermissionsRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("SeedIAMPermissions: %v", err)
	}
	if resp.GetAdminRole().GetRoleId() != "admin-role-1" {
		t.Fatalf("admin_role.id = %q, want admin-role-1", resp.GetAdminRole().GetRoleId())
	}
	if len(catalog.registerCatalogCalls) != 1 || catalog.registerCatalogCalls[0].service != "iam" {
		t.Fatalf("expected exactly one RegisterCatalog(iam, ...) call, got %+v", catalog.registerCatalogCalls)
	}
}

func TestPlatformServer_SeedIAMPermissions_PropagatesError(t *testing.T) {
	// Arrange
	wantErr := errors.New("db unavailable")
	catalog := &fakeCatalogService{registerCatalogErr: wantErr}
	s := newPlatformTestServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{})

	// Act
	_, err := s.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.SeedIAMPermissionsRequest{})))

	// Assert
	if err == nil {
		t.Fatal("SeedIAMPermissions: want error, got nil")
	}
}

func TestPlatformServer_RotateServiceAccountSecret_TranslatesRequestAndResponse(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{rotateClientID: "client-abc", rotateSecret: "new-s3cr3t"}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	resp, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RotateServiceAccountSecretRequest{
		ServiceAccountId: "sa-1",
	})))

	// Assert
	if err != nil {
		t.Fatalf("RotateServiceAccountSecret: %v", err)
	}
	if accounts.gotRotateID != "sa-1" {
		t.Fatalf("RotateKey called with %q, want sa-1", accounts.gotRotateID)
	}
	if resp.GetHydraClientId() != "client-abc" || resp.GetClientSecret() != "new-s3cr3t" {
		t.Fatalf("resp = %+v, want client-abc/new-s3cr3t", resp)
	}
}

func TestPlatformServer_RotateServiceAccountSecret_PropagatesError(t *testing.T) {
	// Arrange
	wantErr := errors.New("hydra unavailable")
	accounts := &fakePlatformAccounts{rotateErr: wantErr}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	_, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.RotateServiceAccountSecretRequest{
		ServiceAccountId: "sa-1",
	})))

	// Assert
	if err == nil {
		t.Fatal("RotateServiceAccountSecret: want error, got nil")
	}
}

// --- ADR-0024: RegisterPermission/RegisterPredefinedRole/SeedIAMPermissions/
// CreateInternalServiceAccount/RotateServiceAccountSecret now
// require an Operator, same as the Operator-management/access-request RPCs
// above.

func newPlatformTestServerAsNonOperator(catalog *fakeCatalogService, accounts *fakePlatformAccounts) *admin.PlatformServer {
	return admin.NewPlatformServer(catalog, rolePermissionCatalog(), accounts, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, &fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{})
}

func TestPlatformServer_RegisterPermission_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	catalog := &fakeCatalogService{}
	s := newPlatformTestServerAsNonOperator(catalog, &fakePlatformAccounts{})

	// Act
	_, err := s.RegisterPermission(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.RegisterPermissionRequest{
		Service:       "application",
		PermissionKey: "application.deploy",
	})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if catalog.gotRegisterService != "" {
		t.Fatalf("expected RegisterPermission not to be called, but service was %q", catalog.gotRegisterService)
	}
}

func TestPlatformServer_RegisterPredefinedRole_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	catalog := &fakeCatalogService{}
	s := newPlatformTestServerAsNonOperator(catalog, &fakePlatformAccounts{})

	// Act
	_, err := s.RegisterPredefinedRole(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.RegisterPredefinedRoleRequest{
		Name:           "roles/application.viewer",
		PermissionKeys: []string{"application.view"},
	})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if catalog.gotPredefinedName != "" {
		t.Fatalf("expected RegisterPredefinedRole not to be called, but name was %q", catalog.gotPredefinedName)
	}
}

func TestPlatformServer_SeedIAMPermissions_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	catalog := &fakeCatalogService{}
	s := newPlatformTestServerAsNonOperator(catalog, &fakePlatformAccounts{})

	// Act
	_, err := s.SeedIAMPermissions(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.SeedIAMPermissionsRequest{})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if len(catalog.registered) != 0 {
		t.Fatalf("expected RegisterPermission not to be called, but got %v", catalog.registered)
	}
}

func TestPlatformServer_RotateServiceAccountSecret_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{rotateClientID: "client-abc", rotateSecret: "new-s3cr3t"}
	s := newPlatformTestServerAsNonOperator(&fakeCatalogService{}, accounts)

	// Act
	_, err := s.RotateServiceAccountSecret(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.RotateServiceAccountSecretRequest{
		ServiceAccountId: "sa-1",
	})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if accounts.gotRotateID != "" {
		t.Fatalf("expected RotateKey not to be called, but id was %q", accounts.gotRotateID)
	}
}

// --- ADR-0026: generalized internal ServiceAccount creation/listing ---

func TestPlatformServer_CreateInternalServiceAccount_CreatesUnderInternalProjectWithGivenName(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{
		createAccount: repo.ServiceAccount{
			ID:            "sa-2",
			ProjectID:     platformTestPlaceholderProjectID,
			Name:          "audit-log-service",
			HydraClientID: new("client-def"),
		},
		createSecret: "s3cr3t-2",
	}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	resp, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if accounts.gotCreateProjectID != platformTestPlaceholderProjectID {
		t.Fatalf("Create called with project_id %q, want the internal project %q", accounts.gotCreateProjectID, platformTestPlaceholderProjectID)
	}
	if accounts.gotCreateName != "audit-log-service" {
		t.Fatalf("Create called with name %q, want audit-log-service", accounts.gotCreateName)
	}
	if resp.GetServiceAccount().GetServiceAccountId() != "sa-2" || resp.GetClientSecret() != "s3cr3t-2" || resp.GetHydraClientId() != "client-def" || resp.GetAlreadyExisted() {
		t.Fatalf("resp = %+v, want sa-2/s3cr3t-2/client-def/already_existed=false", resp)
	}
}

// TestPlatformServer_CreateInternalServiceAccount_ReportsAlreadyExistedWithNoSecret
// covers the re-run path: unlike client_secret (issued once, by design empty
// here), hydra_client_id is not a one-time value, so an operator who lost
// only the client id must be able to recover it without rotating the secret.
func TestPlatformServer_CreateInternalServiceAccount_ReportsAlreadyExistedWithNoSecret(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{
		listAccounts: []repo.ServiceAccount{{
			ID:            "sa-2",
			ProjectID:     platformTestPlaceholderProjectID,
			Name:          "audit-log-service",
			HydraClientID: new("client-def"),
		}},
	}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	resp, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"})))

	// Assert
	if err != nil {
		t.Fatalf("CreateInternalServiceAccount: %v", err)
	}
	if !resp.GetAlreadyExisted() || resp.GetClientSecret() != "" {
		t.Fatalf("resp = %+v, want already_existed=true and empty client_secret", resp)
	}
	if got := resp.GetHydraClientId(); got != "client-def" {
		t.Fatalf("hydra_client_id = %q, want client-def", got)
	}
}

func TestPlatformServer_CreateInternalServiceAccount_RejectsEmptyName(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: ""})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want a connect.Error with CodeInvalidArgument", err)
	}
	if accounts.gotCreateProjectID != "" {
		t.Fatalf("expected Create not to be called, but project_id was %q", accounts.gotCreateProjectID)
	}
}

func TestPlatformServer_CreateInternalServiceAccount_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{createAccount: repo.ServiceAccount{ID: "sa-2"}, createSecret: "s3cr3t"}
	s := newPlatformTestServerAsNonOperator(&fakeCatalogService{}, accounts)

	// Act
	_, err := s.CreateInternalServiceAccount(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.CreateInternalServiceAccountRequest{Name: "audit-log-service"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if accounts.gotCreateProjectID != "" {
		t.Fatalf("expected Create not to be called, but project_id was %q", accounts.gotCreateProjectID)
	}
}

func TestPlatformServer_ListInternalServiceAccounts_ScopesToInternalProject(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{
		listAccounts:      []repo.ServiceAccount{{ID: "sa-1", ProjectID: platformTestPlaceholderProjectID, Name: "project-service"}},
		listNextPageToken: "next",
	}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	resp, err := s.ListInternalServiceAccounts(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListInternalServiceAccountsRequest{PageSize: 10})))

	// Assert
	if err != nil {
		t.Fatalf("ListInternalServiceAccounts: %v", err)
	}
	if accounts.gotListProjectID != platformTestPlaceholderProjectID {
		t.Fatalf("List called with project_id %q, want the internal project %q", accounts.gotListProjectID, platformTestPlaceholderProjectID)
	}
	if len(resp.GetServiceAccounts()) != 1 || resp.GetServiceAccounts()[0].GetServiceAccountId() != "sa-1" || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 1 entry (sa-1) and next_page_token=next", resp)
	}
}

func TestPlatformServer_ListInternalServiceAccounts_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{listAccounts: []repo.ServiceAccount{{ID: "sa-1"}}}
	s := newPlatformTestServerAsNonOperator(&fakeCatalogService{}, accounts)

	// Act
	_, err := s.ListInternalServiceAccounts(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListInternalServiceAccountsRequest{})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

func TestPlatformServer_ListProjectServiceAccounts_ListsGivenProject(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{
		listAccounts:      []repo.ServiceAccount{{ID: "sa-9", ProjectID: "project-42", Name: "worker"}},
		listNextPageToken: "next",
	}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	resp, err := s.ListProjectServiceAccounts(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListProjectServiceAccountsRequest{ProjectId: "project-42", PageSize: 10})))

	// Assert
	if err != nil {
		t.Fatalf("ListProjectServiceAccounts: %v", err)
	}
	if accounts.gotListProjectID != "project-42" {
		t.Fatalf("List called with project_id %q, want %q", accounts.gotListProjectID, "project-42")
	}
	if len(resp.GetServiceAccounts()) != 1 || resp.GetServiceAccounts()[0].GetServiceAccountId() != "sa-9" || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 1 entry (sa-9) and next_page_token=next", resp)
	}
}

func TestPlatformServer_ListProjectServiceAccounts_RejectsEmptyProjectID(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{}
	s := newPlatformTestServer(&fakeCatalogService{}, rolePermissionCatalog(), accounts)

	// Act
	_, err := s.ListProjectServiceAccounts(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListProjectServiceAccountsRequest{ProjectId: ""})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeInvalidArgument {
		t.Fatalf("err = %v, want a connect.Error with CodeInvalidArgument", err)
	}
	if accounts.gotListProjectID != "" {
		t.Fatalf("expected List not to be called, but project_id was %q", accounts.gotListProjectID)
	}
}

func TestPlatformServer_ListProjectServiceAccounts_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	accounts := &fakePlatformAccounts{listAccounts: []repo.ServiceAccount{{ID: "sa-9"}}}
	s := newPlatformTestServerAsNonOperator(&fakeCatalogService{}, accounts)

	// Act
	_, err := s.ListProjectServiceAccounts(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListProjectServiceAccountsRequest{ProjectId: "project-42"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

// --- ADR-0025: trusted system service registry ---

func newTrustedSystemServiceTestServer(trusted *fakePlatformTrustedSystemServices, bindings *fakePlatformRoleBindingCreator, operators *fakePlatformOperatorGuard) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, operators, trusted, bindings, &fakePlatformServiceGroups{})
}

// newGrantProjectAdminRoleTestServer is newTrustedSystemServiceTestServer plus
// a caller-supplied catalog (ADR-0031's GrantProjectAdminRole resolves the
// "strategos" basic role via catalog.GetRoleByName, unlike GrantRoleToServiceGroup
// which takes role_id directly from the request and never touches the
// catalog - every other test in this section is happy with a bare
// &fakeCatalogService{}).
func newGrantProjectAdminRoleTestServer(catalog *fakeCatalogService, trusted *fakePlatformTrustedSystemServices, bindings *fakePlatformRoleBindingCreator) *admin.PlatformServer {
	return admin.NewPlatformServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, trusted, bindings, &fakePlatformServiceGroups{})
}

func TestPlatformServer_RegisterTrustedSystemService_RegistersWithCallerAsGrantedBy(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RegisterTrustedSystemServiceRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	if trusted.gotRegisterSA != "sa-1" || trusted.gotRegisterGranter != "operator-1" {
		t.Fatalf("Register called with (%q, %q), want (sa-1, operator-1)", trusted.gotRegisterSA, trusted.gotRegisterGranter)
	}
}

func TestPlatformServer_RegisterTrustedSystemService_PassesTheServiceGroupThrough(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})
	req := withOperatorCallerHeaders(&iamv1.RegisterTrustedSystemServiceRequest{ServiceAccountId: "sa-b", ServiceGroup: "orchestrator"})

	// Act
	_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	if trusted.gotRegisterServiceGroup != "orchestrator" {
		t.Fatalf("Register got service group %q, want orchestrator", trusted.gotRegisterServiceGroup)
	}
}

func TestPlatformServer_RegisterTrustedSystemService_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.RegisterTrustedSystemService(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.RegisterTrustedSystemServiceRequest{ServiceAccountId: "sa-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if trusted.gotRegisterSA != "" {
		t.Fatalf("expected Register not to be called, but it was called with %q", trusted.gotRegisterSA)
	}
}

func TestPlatformServer_RevokeTrustedSystemService_DelegatesToService(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: "sa-1"})))

	// Assert
	if err != nil {
		t.Fatalf("RevokeTrustedSystemService: %v", err)
	}
	if trusted.gotRevoke != "sa-1" {
		t.Fatalf("Revoke called with %q, want sa-1", trusted.gotRevoke)
	}
}

func TestPlatformServer_RevokeTrustedSystemService_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	trusted := &fakePlatformTrustedSystemServices{}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.RevokeTrustedSystemService(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.RevokeTrustedSystemServiceRequest{ServiceAccountId: "sa-1"})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if trusted.gotRevoke != "" {
		t.Fatalf("expected Revoke not to be called, but it was called with %q", trusted.gotRevoke)
	}
}

func TestPlatformServer_ListTrustedSystemServices_TranslatesResponse(t *testing.T) {
	// Arrange
	granted := time.Unix(6000, 0)
	trusted := &fakePlatformTrustedSystemServices{
		listResult: []repo.TrustedSystemService{{ServiceAccountID: "sa-1", GrantedBy: "operator-1", GrantedAt: granted}},
		listToken:  "next",
	}
	s := newTrustedSystemServiceTestServer(trusted, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	resp, err := s.ListTrustedSystemServices(connecttest.WithRequest(t, context.Background(), withOperatorCallerHeaders(&iamv1.ListTrustedSystemServicesRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("ListTrustedSystemServices: %v", err)
	}
	if len(resp.GetTrustedSystemServices()) != 1 || resp.GetNextPageToken() != "next" {
		t.Fatalf("resp = %+v, want 1 entry and next_page_token=next", resp)
	}
	got := resp.GetTrustedSystemServices()[0]
	if got.GetServiceAccountId() != "sa-1" || got.GetGrantedBy() != "operator-1" || !got.GetGrantTime().AsTime().Equal(granted) {
		t.Fatalf("trusted_system_services[0] = %+v, want service_account_id=sa-1 granted_by=operator-1 granted_at=%v", got, granted)
	}
}

func TestPlatformServer_ListTrustedSystemServices_DeniesWhenCallerIsNotAnOperator(t *testing.T) {
	// Arrange
	s := newTrustedSystemServiceTestServer(&fakePlatformTrustedSystemServices{}, &fakePlatformRoleBindingCreator{}, &fakePlatformOperatorGuard{})

	// Act
	_, err := s.ListTrustedSystemServices(connecttest.WithRequest(t, context.Background(), withNonOperatorCallerHeaders(&iamv1.ListTrustedSystemServicesRequest{})))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

// --- ADR-0031: GrantProjectAdminRole ---

func TestPlatformServer_GrantProjectAdminRole_ResolvesAdminRoleByNameAndCreatesBinding(t *testing.T) {
	// Arrange: Permissions non-empty represents an environment where
	// SeedIAMPermissions has already run - the "strategos" role actually
	// grants something, unlike the migration-only default of '' (see the
	// DeniesWhenAdminRoleHasNoPermissionsSeededYet test below).
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Type: "basic", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0)}}
	trusted := &fakePlatformTrustedSystemServices{}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := newGrantProjectAdminRoleTestServer(catalog, trusted, bindings)
	req := withTrustedServiceCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
	}, "sa-1")

	// Act
	resp, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GrantProjectAdminRole: %v", err)
	}
	if catalog.gotGetRoleByNameArg != "strategos" {
		t.Fatalf("GetRoleByName called with %q, want strategos", catalog.gotGetRoleByNameArg)
	}
	wantBinding := rbac.RoleBinding{ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalUser, ID: "alice"}, RoleID: "admin-role-1"}
	if bindings.gotCreateArg != wantBinding {
		t.Fatalf("Create called with %+v, want %+v", bindings.gotCreateArg, wantBinding)
	}
	if resp.GetRoleBindingId() != "binding-1" {
		t.Fatalf("resp.Id = %q, want binding-1", resp.GetRoleBindingId())
	}
}

func TestPlatformServer_GrantProjectAdminRole_DeniesWhenAdminRoleHasNoPermissionsSeededYet(t *testing.T) {
	// Arrange: a fresh environment where the schema has been migrated (so
	// the "strategos" basic role row exists - db/migrations/000015,
	// renamed by this change's follow-up migration) but nobody has ever run
	// SeedIAMPermissions yet, so its permission_bitmask is still the
	// column default ''. Granting this toothless role would let
	// CreateProject silently succeed while its new Owner can do nothing at
	// all on the Project they just created.
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1", Type: "basic", Name: "strategos"}}
	trusted := &fakePlatformTrustedSystemServices{}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := newGrantProjectAdminRoleTestServer(catalog, trusted, bindings)
	req := withTrustedServiceCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{
		ProjectId: "proj-1",
		Principal: &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "alice"},
	}, "sa-1")

	// Act
	_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want a connect.Error with CodeFailedPrecondition", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantProjectAdminRole_DeniesUntrustedServiceAccount(t *testing.T) {
	// Arrange
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1"}}
	trusted := &fakePlatformTrustedSystemServices{}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := newGrantProjectAdminRoleTestServer(catalog, trusted, bindings)
	req := withServiceAccountCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{ProjectId: "proj-1"}, "sa-2")

	// Act
	_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if catalog.gotGetRoleByNameArg != "" {
		t.Fatalf("expected GetRoleByName not to be called, but it was called with %q", catalog.gotGetRoleByNameArg)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantProjectAdminRole_DeniesAUserPrincipalEvenIfSomehowTrusted(t *testing.T) {
	// Arrange: only a ServiceAccount principal may call this RPC - a User
	// principal must be rejected outright regardless of registry contents,
	// same guard as GrantRoleToServiceGroup.
	catalog := &fakeCatalogService{getRoleByNameResult: repo.Role{ID: "admin-role-1"}}
	trusted := &fakePlatformTrustedSystemServices{}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := newGrantProjectAdminRoleTestServer(catalog, trusted, bindings)
	req := withOperatorCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{ProjectId: "proj-1"})

	// Act
	_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantProjectAdminRole_PropagatesGetRoleByNameError(t *testing.T) {
	// Arrange
	wantErr := errors.New("admin role not seeded yet")
	catalog := &fakeCatalogService{getRoleByNameErr: wantErr}
	trusted := &fakePlatformTrustedSystemServices{}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	s := newGrantProjectAdminRoleTestServer(catalog, trusted, bindings)
	req := withTrustedServiceCallerHeaders(&iamv1.GrantProjectAdminRoleRequest{ProjectId: "proj-1"}, "sa-1")

	// Act
	_, err := s.GrantProjectAdminRole(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err == nil {
		t.Fatal("GrantProjectAdminRole: want error, got nil")
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("expected Create not to be called, but got %+v", bindings.gotCreateArg)
	}
}

// --- GrantRoleToServiceGroup: replaces the former ListRoleBindings/
// ListGroupMembers bypass RPCs. Unlike GrantProjectAdminRole, the grantee is
// never a request field - it is always the resolved caller itself. ---

// --- Notification Service: ListOperators widened to also accept a trusted
// system service (design doc 4.3節). The former ListRoleBindings/
// ListGroupMembers bypass RPCs (Notification Service Phase 4) were removed:
// notification-worker now calls the tenant IamAdminService's own
// ListRoleBindings/ListGroupMembers, holding a "iam.security.reviewer"
// RoleBinding granted via GrantRoleToServiceGroup below ---

func newFanOutReadTestServer(bindings *fakePlatformRoleBindingCreator, groupMembers *fakePlatformServiceGroups, operators *fakePlatformOperatorGuard) *admin.PlatformServer {
	return admin.NewPlatformServer(&fakeCatalogService{}, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, operators, &fakePlatformTrustedSystemServices{}, bindings, groupMembers)
}

func TestPlatformServer_ListOperators_AllowsATrustedSystemServiceInAdditionToAnOperator(t *testing.T) {
	// Arrange: notification-worker's OPERATOR-scope fan-out (design doc
	// 4.3節) needs this RPC too, not just Operator Console - this is the
	// widened guard's whole point (requireOperatorOrTrustedSystemService).
	operators := &fakePlatformOperatorGuard{listResult: []string{"user-1"}}
	s := newFanOutReadTestServer(&fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{}, operators)
	req := withTrustedServiceCallerHeaders(&iamv1.ListOperatorsRequest{}, "sa-1")

	// Act
	resp, err := s.ListOperators(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("ListOperators: %v", err)
	}
	if len(resp.GetUserIds()) != 1 {
		t.Fatalf("resp = %+v, want 1 user id", resp)
	}
}

func TestPlatformServer_ListOperators_StillDeniesAPlainServiceAccount(t *testing.T) {
	// Arrange: the widened guard is "operator OR trusted system service",
	// not "any caller" - an ordinary tenant ServiceAccount with neither
	// claim must still be refused.
	operators := &fakePlatformOperatorGuard{listResult: []string{"user-1"}}
	s := newFanOutReadTestServer(&fakePlatformRoleBindingCreator{}, &fakePlatformServiceGroups{}, operators)
	req := withServiceAccountCallerHeaders(&iamv1.ListOperatorsRequest{}, "sa-2")

	// Act
	_, err := s.ListOperators(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) || connectErr.Code() != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want a connect.Error with CodePermissionDenied", err)
	}
}

// --- GrantRoleToServiceGroup (ADR-0098): the grantee is always the service
// group of the authenticated caller, and the role must be one the service
// declared grantable. ---

// serviceGroupGrantFixture is a trusted per-cluster ServiceAccount that belongs to
// the orchestrator service, whose declared grantable roles include "roles/x".
func serviceGroupGrantFixture(role repo.Role, opts ...admin.PlatformServerOption) (*fakeCatalogService, *fakePlatformTrustedSystemServices, *fakePlatformRoleBindingCreator, *fakePlatformServiceGroups, *admin.PlatformServer) {
	catalog := &fakeCatalogService{getRoleByNameResult: role}
	trusted := &fakePlatformTrustedSystemServices{
		byServiceAccountID: map[string]repo.TrustedSystemService{
			"sa-cluster-b": {ServiceAccountID: "sa-cluster-b", ServiceGroup: new("orchestrator")},
			"sa-no-group":  {ServiceAccountID: "sa-no-group"},
		},
		grantableRoles: map[string][]string{"orchestrator": {"roles/x"}},
	}
	bindings := &fakePlatformRoleBindingCreator{createID: "binding-1"}
	groups := &fakePlatformServiceGroups{}
	s := admin.NewPlatformServer(catalog, rolePermissionCatalog(), &fakePlatformAccounts{}, nil, platformTestPlaceholderProjectID, &fakeAccessRequestService{}, &fakePlatformOperatorGuard{}, trusted, bindings, groups, opts...)
	return catalog, trusted, bindings, groups, s
}

func predefinedRoleWithPermissions(id, name string) repo.Role {
	return repo.Role{ID: id, Type: "predefined", Name: name, Permissions: rbac.NewPermissionSet().WithBit(0)}
}

func TestPlatformServer_GrantRoleToServiceGroup_BindsTheCallersServiceGroupNotTheCaller(t *testing.T) {
	// Arrange
	catalog, _, bindings, groups, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	resp, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("GrantRoleToServiceGroup: %v", err)
	}
	if catalog.gotGetRoleByNameArg != "roles/x" || groups.gotEnsureService != "orchestrator" {
		t.Fatalf("looked up role %q and group of %q, want roles/x and orchestrator", catalog.gotGetRoleByNameArg, groups.gotEnsureService)
	}
	want := rbac.RoleBinding{ProjectID: "proj-1", Principal: rbac.Principal{Type: rbac.PrincipalGroup, ID: "group-orchestrator-controllers"}, RoleID: "role-x-id"}
	if bindings.gotCreateArg != want {
		t.Fatalf("Create called with %+v, want %+v (the caller's service group, not the caller)", bindings.gotCreateArg, want)
	}
	if resp.GetRoleBindingId() != "binding-1" || resp.GetPrincipal().GetPrincipalId() != "group-orchestrator-controllers" {
		t.Fatalf("resp = %+v, want binding-1 for the service group", resp)
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_DeniesARoleTheServiceDidNotDeclare(t *testing.T) {
	// Arrange: "roles/y" is a perfectly good predefined role, just not declared.
	_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-y-id", "roles/y"))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/y"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v for an undeclared role", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_DeniesABasicRoleEvenWhenDeclared(t *testing.T) {
	// Arrange: declaring "strategos" must not let a service hand out the admin role.
	catalog, trusted, bindings, _, s := serviceGroupGrantFixture(repo.Role{ID: "admin-id", Type: "basic", Name: "strategos", Permissions: rbac.NewPermissionSet().WithBit(0)})
	_ = catalog
	trusted.grantableRoles["orchestrator"] = []string{"strategos"}
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "strategos"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("err = %v, want PermissionDenied", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v for a basic role", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_FailsPreconditionWhenTheRoleHasNoPermissionsYet(t *testing.T) {
	// Arrange: granting a toothless role would let the service "succeed" while unable to act.
	_, _, bindings, _, s := serviceGroupGrantFixture(repo.Role{ID: "role-x-id", Type: "predefined", Name: "roles/x"})
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v for an unseeded role", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_FailsPreconditionWhenTheCallerBelongsToNoService(t *testing.T) {
	// Arrange
	_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-no-group")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v for a caller without a service group", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_FailsPreconditionWhenTheServiceHasNotDeclaredAnythingYet(t *testing.T) {
	// Arrange: the catalog was never pulled, so no row for the service exists to hold a declaration.
	_, trusted, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
	delete(trusted.grantableRoles, "orchestrator")
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("err = %v, want FailedPrecondition", err)
	}
	if bindings.gotCreateArg != (rbac.RoleBinding{}) {
		t.Fatalf("Create called with %+v without a declaration", bindings.gotCreateArg)
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_DeniesUntrustedCallersAndUsers(t *testing.T) {
	cases := map[string]func() *iamv1.GrantRoleToServiceGroupRequest{
		"plain service account": func() *iamv1.GrantRoleToServiceGroupRequest {
			return withServiceAccountCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")
		},
		"operator user": func() *iamv1.GrantRoleToServiceGroupRequest {
			return withOperatorCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"})
		},
	}
	for name, newReq := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			catalog, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))

			// Act
			_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), newReq()))

			// Assert
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("err = %v, want PermissionDenied", err)
			}
			if catalog.gotGetRoleByNameArg != "" || bindings.gotCreateArg != (rbac.RoleBinding{}) {
				t.Fatalf("expected no lookup or binding, got lookup=%q create=%+v", catalog.gotGetRoleByNameArg, bindings.gotCreateArg)
			}
		})
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_RejectsMissingFields(t *testing.T) {
	cases := map[string]*iamv1.GrantRoleToServiceGroupRequest{
		"no project": {RoleName: "roles/x"},
		"no role":    {ProjectId: "proj-1"},
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			// Arrange
			_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
			req := withTrustedServiceCallerHeaders(msg, "sa-cluster-b")

			// Act
			_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("err = %v, want InvalidArgument", err)
			}
			if bindings.gotCreateArg != (rbac.RoleBinding{}) {
				t.Fatalf("Create called with %+v", bindings.gotCreateArg)
			}
		})
	}
}

func TestPlatformServer_GrantRoleToServiceGroup_ReportsAnExistingBindingAsAlreadyExists(t *testing.T) {
	// Arrange: callers treat AlreadyExists as success, so the mapping must survive.
	_, _, bindings, _, s := serviceGroupGrantFixture(predefinedRoleWithPermissions("role-x-id", "roles/x"))
	bindings.err = repo.ErrRoleBindingAlreadyExists
	req := withTrustedServiceCallerHeaders(&iamv1.GrantRoleToServiceGroupRequest{ProjectId: "proj-1", RoleName: "roles/x"}, "sa-cluster-b")

	// Act
	_, err := s.GrantRoleToServiceGroup(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("err = %v, want AlreadyExists", err)
	}
}
