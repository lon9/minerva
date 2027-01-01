package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/workloadidentity"
)

// fakeBindingService is an in-memory double for the subset of
// *workloadidentity.BindingService the Connect handler needs.
type fakeBindingService struct {
	createErr error
	deleteErr error

	created    workloadidentity.Binding
	stored     map[string]workloadidentity.Binding
	listResult []workloadidentity.Binding

	createCalls                   int
	gotCreateSA, gotCreateSubject string
	gotCreateCluster              string
	gotDeleteID                   string
	gotListSA                     string
	gotListProject                string
}

func (f *fakeBindingService) Create(_ context.Context, serviceAccountID, subject, clusterID string) (workloadidentity.Binding, error) {
	f.createCalls++
	f.gotCreateSA, f.gotCreateSubject, f.gotCreateCluster = serviceAccountID, subject, clusterID
	if f.createErr != nil {
		return workloadidentity.Binding{}, f.createErr
	}
	return f.created, nil
}

func (f *fakeBindingService) Get(_ context.Context, id string) (workloadidentity.Binding, error) {
	b, ok := f.stored[id]
	if !ok {
		return workloadidentity.Binding{}, workloadidentity.ErrBindingNotFound
	}
	return b, nil
}

func (f *fakeBindingService) Delete(_ context.Context, id string) error {
	f.gotDeleteID = id
	return f.deleteErr
}

func (f *fakeBindingService) List(_ context.Context, serviceAccountID string) ([]workloadidentity.Binding, error) {
	f.gotListSA = serviceAccountID
	return f.listResult, nil
}

func (f *fakeBindingService) ListByProject(_ context.Context, projectID string) ([]workloadidentity.Binding, error) {
	f.gotListProject = projectID
	return f.listResult, nil
}

// fakeOwnershipVerifier is a double for the Application Service ownership check.
type fakeOwnershipVerifier struct {
	err error
	// jobErr is what VerifyJobOwnership answers; Jobs are Application Service's too, but
	// they fail independently of an Application's check.
	jobErr error

	calls                                            int
	gotProjectID, gotEnvironmentID, gotApplicationID string

	jobCalls                                       int
	gotJobProjectID, gotJobEnvironmentID, gotJobID string
}

func (f *fakeOwnershipVerifier) VerifyJobOwnership(_ context.Context, projectID, environmentID, jobID string) (string, error) {
	f.jobCalls++
	f.gotJobProjectID, f.gotJobEnvironmentID, f.gotJobID = projectID, environmentID, jobID
	if f.jobErr != nil {
		return "", f.jobErr
	}
	return "north", nil
}

func (f *fakeOwnershipVerifier) VerifyApplicationOwnership(_ context.Context, projectID, environmentID, applicationID string) (string, error) {
	f.calls++
	f.gotProjectID, f.gotEnvironmentID, f.gotApplicationID = projectID, environmentID, applicationID
	if f.err != nil {
		return "", f.err
	}
	return "west", nil
}

// fakeFunctionOwnershipVerifier is a double for the Function Service ownership check.
type fakeFunctionOwnershipVerifier struct {
	err error

	calls                                         int
	gotProjectID, gotEnvironmentID, gotFunctionID string
}

func (f *fakeFunctionOwnershipVerifier) VerifyFunctionOwnership(_ context.Context, projectID, environmentID, functionID string) (string, error) {
	f.calls++
	f.gotProjectID, f.gotEnvironmentID, f.gotFunctionID = projectID, environmentID, functionID
	if f.err != nil {
		return "", f.err
	}
	return "east", nil
}

type bindingHarness struct {
	server      *admin.Server
	accounts    *fakeServiceAccountService
	bindings    *fakeBindingService
	ownership   *fakeOwnershipVerifier
	fnOwnership *fakeFunctionOwnershipVerifier
	authz       *fakePermissionChecker
}

func newBindingHarness(authz *fakePermissionChecker) bindingHarness {
	h := newBindingHarnessWithoutFunctions(authz)
	h.fnOwnership = &fakeFunctionOwnershipVerifier{}
	h.server = admin.NewServer(nil, h.accounts, nil, nil, nil, nil, nil, nil, authz,
		admin.WithWorkloadIdentityBindings(h.bindings, h.ownership, h.fnOwnership))
	return h
}

// newBindingHarnessWithoutFunctions leaves Function Service unconfigured, as a
// deployment without function-admin would.
func newBindingHarnessWithoutFunctions(authz *fakePermissionChecker) bindingHarness {
	h := bindingHarness{
		accounts:  &fakeServiceAccountService{getAccount: repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-1", Name: "deployer"}},
		bindings:  &fakeBindingService{created: workloadidentity.Binding{ID: "wib-1", ServiceAccountID: "sa-1", Subject: "system:serviceaccount:env-env-1:app-1"}},
		ownership: &fakeOwnershipVerifier{},
		authz:     authz,
	}
	h.server = admin.NewServer(nil, h.accounts, nil, nil, nil, nil, nil, nil, authz,
		admin.WithWorkloadIdentityBindings(h.bindings, h.ownership, nil))
	return h
}

func createFunctionBindingRequest() *iamv1.CreateWorkloadIdentityBindingRequest {
	return withCallerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
		ProjectId: "proj-1", ServiceAccountId: "sa-1", EnvironmentId: "env-1", FunctionId: "fn-1",
	})
}

func TestServer_CreateWorkloadIdentityBinding_BindsAFunctionToTheClusterItRunsOn(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createFunctionBindingRequest()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "system:serviceaccount:env-env-1:fn-1", h.bindings.gotCreateSubject)
	require.Equal(t, "east", h.bindings.gotCreateCluster)
	require.Equal(t, "proj-1", h.fnOwnership.gotProjectID)
	require.Equal(t, "env-1", h.fnOwnership.gotEnvironmentID)
	require.Equal(t, "fn-1", h.fnOwnership.gotFunctionID)
	require.Zero(t, h.ownership.calls, "a Function binding must not ask Application Service")
}

func TestServer_CreateWorkloadIdentityBinding_RejectsFunctionOfAnotherProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.fnOwnership.err = admin.ErrFunctionNotOwned

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createFunctionBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeNotFound)
	require.Zero(t, h.bindings.createCalls, "the subject of a foreign Function must never be bound")
}

func TestServer_CreateWorkloadIdentityBinding_FailsClosedWhenFunctionOwnershipCheckIsUnavailable(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.fnOwnership.err = errors.New("function service unreachable")

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createFunctionBindingRequest()))

	// Assert
	require.Error(t, err)
	require.NotEqual(t, connect.CodeNotFound, connect.CodeOf(err), "an outage must not look like a missing Function")
	require.Zero(t, h.bindings.createCalls)
}

func createJobBindingRequest() *iamv1.CreateWorkloadIdentityBindingRequest {
	return withCallerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
		ProjectId: "proj-1", ServiceAccountId: "sa-1", EnvironmentId: "env-1", JobId: "job-1",
	})
}

func TestServer_CreateWorkloadIdentityBinding_BindsAJobToTheClusterItRunsOn(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createJobBindingRequest()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "system:serviceaccount:env-env-1:job-1", h.bindings.gotCreateSubject)
	require.Equal(t, "north", h.bindings.gotCreateCluster)
	require.Equal(t, "proj-1", h.ownership.gotJobProjectID)
	require.Equal(t, "env-1", h.ownership.gotJobEnvironmentID)
	require.Equal(t, "job-1", h.ownership.gotJobID)
	require.Zero(t, h.ownership.calls, "a Job binding must not be checked as an Application")
	require.Zero(t, h.fnOwnership.calls, "a Job binding must not ask Function Service")
}

func TestServer_CreateWorkloadIdentityBinding_RejectsJobOfAnotherProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.ownership.jobErr = admin.ErrJobNotOwned

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createJobBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeNotFound)
	require.Zero(t, h.bindings.createCalls, "the subject of a foreign Job must never be bound")
}

func TestServer_CreateWorkloadIdentityBinding_FailsClosedWhenJobOwnershipCheckIsUnavailable(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.ownership.jobErr = errors.New("application service unreachable")

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createJobBindingRequest()))

	// Assert
	require.Error(t, err)
	require.NotEqual(t, connect.CodeNotFound, connect.CodeOf(err), "an outage must not look like a missing Job")
	require.Zero(t, h.bindings.createCalls)
}

func TestServer_CreateWorkloadIdentityBinding_RejectsMoreThanOneOrNoneOfApplicationFunctionAndJob(t *testing.T) {
	for name, mutate := range map[string]func(*iamv1.CreateWorkloadIdentityBindingRequest){
		"application and job": func(r *iamv1.CreateWorkloadIdentityBindingRequest) { r.ApplicationId, r.JobId = "app-1", "job-1" },
		"function and job": func(r *iamv1.CreateWorkloadIdentityBindingRequest) {
			r.ApplicationId, r.FunctionId, r.JobId = "", "fn-1", "job-1"
		},
		"all three": func(r *iamv1.CreateWorkloadIdentityBindingRequest) {
			r.ApplicationId, r.FunctionId, r.JobId = "app-1", "fn-1", "job-1"
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newBindingHarness(newAllowAllPermissionChecker())
			req := createBindingRequest()
			mutate(req)

			// Act
			_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			requireCode(t, err, connect.CodeInvalidArgument)
			require.Zero(t, h.ownership.calls)
			require.Zero(t, h.ownership.jobCalls)
			require.Zero(t, h.fnOwnership.calls)
			require.Zero(t, h.bindings.createCalls)
		})
	}
}

func TestServer_CreateWorkloadIdentityBinding_RejectsBothOrNeitherOfApplicationAndFunction(t *testing.T) {
	for name, mutate := range map[string]func(*iamv1.CreateWorkloadIdentityBindingRequest){
		"both":    func(r *iamv1.CreateWorkloadIdentityBindingRequest) { r.ApplicationId, r.FunctionId = "app-1", "fn-1" },
		"neither": func(r *iamv1.CreateWorkloadIdentityBindingRequest) { r.ApplicationId, r.FunctionId = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newBindingHarness(newAllowAllPermissionChecker())
			req := createBindingRequest()
			mutate(req)

			// Act
			_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			requireCode(t, err, connect.CodeInvalidArgument)
			require.Zero(t, h.ownership.calls)
			require.Zero(t, h.fnOwnership.calls)
			require.Zero(t, h.bindings.createCalls)
		})
	}
}

func TestServer_CreateWorkloadIdentityBinding_FunctionBindingIsUnimplementedWithoutFunctionService(t *testing.T) {
	// Arrange
	h := newBindingHarnessWithoutFunctions(newAllowAllPermissionChecker())

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createFunctionBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeUnimplemented)
	require.Zero(t, h.bindings.createCalls)
}

func createBindingRequest() *iamv1.CreateWorkloadIdentityBindingRequest {
	return withCallerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
		ProjectId: "proj-1", ServiceAccountId: "sa-1", EnvironmentId: "env-1", ApplicationId: "app-1",
	})
}

func requireCode(t *testing.T, err error, want connect.Code) {
	t.Helper()
	var connectErr *connect.Error
	require.True(t, errors.As(err, &connectErr), "err = %v, want a connect.Error", err)
	require.Equal(t, want, connectErr.Code())
}

func TestServer_CreateWorkloadIdentityBinding_BindsSubjectBuiltFromEnvironmentAndApplication(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())

	// Act
	resp, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "sa-1", h.bindings.gotCreateSA)
	require.Equal(t, "system:serviceaccount:env-env-1:app-1", h.bindings.gotCreateSubject)
	require.Equal(t, "wib-1", resp.GetWorkloadIdentityBindingId())
	require.Equal(t, "system:serviceaccount:env-env-1:app-1", resp.GetSubject())
	require.Equal(t, "proj-1", h.authz.GotProjectID)
	require.Equal(t, admin.PermissionWorkloadIdentityBindingCreate, h.authz.GotPermissionKey)
}

func TestServer_CreateWorkloadIdentityBinding_BindsToTheClusterTheApplicationRunsOn(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "west", h.bindings.gotCreateCluster)
}

func TestServer_CreateWorkloadIdentityBinding_VerifiesApplicationBelongsToCallersProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "proj-1", h.ownership.gotProjectID)
	require.Equal(t, "env-1", h.ownership.gotEnvironmentID)
	require.Equal(t, "app-1", h.ownership.gotApplicationID)
}

func TestServer_CreateWorkloadIdentityBinding_DeniesCallerWithoutPermissionBeforeAnyLookup(t *testing.T) {
	// Arrange
	h := newBindingHarness(newDenyAllPermissionChecker())

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Zero(t, h.ownership.calls, "an unauthorised caller must not be able to probe Applications")
	require.Zero(t, h.bindings.createCalls)
}

func TestServer_CreateWorkloadIdentityBinding_RejectsServiceAccountOfAnotherProject(t *testing.T) {
	// Arrange: sa-1 belongs to proj-2, the caller is admin of proj-1.
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.accounts.getAccount = repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-2"}

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeNotFound)
	require.Zero(t, h.bindings.createCalls)
}

func TestServer_CreateWorkloadIdentityBinding_RejectsApplicationOfAnotherProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.ownership.err = admin.ErrApplicationNotOwned

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeNotFound)
	require.Zero(t, h.bindings.createCalls, "the subject of a foreign Application must never be bound")
}

func TestServer_CreateWorkloadIdentityBinding_FailsClosedWhenOwnershipCheckIsUnavailable(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.ownership.err = errors.New("application service unreachable")

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeInternal)
	require.Zero(t, h.bindings.createCalls)
}

func TestServer_CreateWorkloadIdentityBinding_RejectsMalformedEnvironmentOrApplicationID(t *testing.T) {
	for name, tc := range map[string]struct{ env, app string }{
		"empty environment":            {"", "app-1"},
		"empty application":            {"env-1", ""},
		"colon could splice a subject": {"env-1", "app-1:extra"},
	} {
		t.Run(name, func(t *testing.T) {
			// Arrange
			h := newBindingHarness(newAllowAllPermissionChecker())
			req := withCallerHeaders(&iamv1.CreateWorkloadIdentityBindingRequest{
				ProjectId: "proj-1", ServiceAccountId: "sa-1", EnvironmentId: tc.env, ApplicationId: tc.app,
			})

			// Act
			_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			requireCode(t, err, connect.CodeInvalidArgument)
			require.Zero(t, h.bindings.createCalls)
		})
	}
}

func TestServer_CreateWorkloadIdentityBinding_MapsDuplicateToAlreadyExists(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.bindings.createErr = workloadidentity.ErrBindingAlreadyExists

	// Act
	_, err := h.server.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeAlreadyExists)
}

func TestServer_CreateWorkloadIdentityBinding_IsUnimplementedWithoutBindingsConfigured(t *testing.T) {
	// Arrange
	s := admin.NewServer(nil, &fakeServiceAccountService{}, nil, nil, nil, nil, nil, nil, newAllowAllPermissionChecker())

	// Act
	_, err := s.CreateWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), createBindingRequest()))

	// Assert
	requireCode(t, err, connect.CodeUnimplemented)
}

func TestServer_ListWorkloadIdentityBindings_ReturnsBindingsOfServiceAccountInProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.bindings.listResult = []workloadidentity.Binding{{ID: "wib-1", ServiceAccountID: "sa-1", Subject: "system:serviceaccount:env-env-1:app-1"}}
	req := withCallerHeaders(&iamv1.ListWorkloadIdentityBindingsRequest{ProjectId: "proj-1", ServiceAccountId: "sa-1"})

	// Act
	resp, err := h.server.ListWorkloadIdentityBindings(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	require.NoError(t, err)
	require.Len(t, resp.GetBindings(), 1)
	require.Equal(t, "wib-1", resp.GetBindings()[0].GetWorkloadIdentityBindingId())
	require.Equal(t, "sa-1", h.bindings.gotListSA)
	require.Equal(t, admin.PermissionWorkloadIdentityBindingRead, h.authz.GotPermissionKey)
}

func TestServer_ListWorkloadIdentityBindings_RejectsServiceAccountOfAnotherProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.accounts.getAccount = repo.ServiceAccount{ID: "sa-1", ProjectID: "proj-2"}
	req := withCallerHeaders(&iamv1.ListWorkloadIdentityBindingsRequest{ProjectId: "proj-1", ServiceAccountId: "sa-1"})

	// Act
	_, err := h.server.ListWorkloadIdentityBindings(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	requireCode(t, err, connect.CodeNotFound)
	require.Empty(t, h.bindings.gotListSA)
}

func TestServer_ListWorkloadIdentityBindings_WithoutAServiceAccountReturnsTheProjects(t *testing.T) {
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.bindings.listResult = []workloadidentity.Binding{{ID: "wib-1", ServiceAccountID: "sa-1"}, {ID: "wib-2", ServiceAccountID: "sa-2"}}
	req := withCallerHeaders(&iamv1.ListWorkloadIdentityBindingsRequest{ProjectId: "proj-1"})

	resp, err := h.server.ListWorkloadIdentityBindings(connecttest.WithRequest(t, context.Background(), req))

	require.NoError(t, err)
	require.Len(t, resp.GetBindings(), 2)
	require.Equal(t, "proj-1", h.bindings.gotListProject)
	require.Equal(t, admin.PermissionWorkloadIdentityBindingRead, h.authz.GotPermissionKey)
	require.Empty(t, h.bindings.gotListSA)
}

func TestServer_ListWorkloadIdentityBindings_DeniesTheProjectListWithoutThePermission(t *testing.T) {
	h := newBindingHarness(newDenyAllPermissionChecker())
	req := withCallerHeaders(&iamv1.ListWorkloadIdentityBindingsRequest{ProjectId: "proj-1"})

	_, err := h.server.ListWorkloadIdentityBindings(connecttest.WithRequest(t, context.Background(), req))

	requireCode(t, err, connect.CodePermissionDenied)
	require.Empty(t, h.bindings.gotListProject)
}

func deleteBindingRequest(id string) *iamv1.DeleteWorkloadIdentityBindingRequest {
	return withCallerHeaders(&iamv1.DeleteWorkloadIdentityBindingRequest{WorkloadIdentityBindingId: id})
}

func TestServer_DeleteWorkloadIdentityBinding_AuthorisesAgainstTheBindingsOwningProject(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())
	h.bindings.stored = map[string]workloadidentity.Binding{"wib-1": {ID: "wib-1", ServiceAccountID: "sa-1"}}

	// Act
	_, err := h.server.DeleteWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), deleteBindingRequest("wib-1")))

	// Assert
	require.NoError(t, err)
	require.Equal(t, "wib-1", h.bindings.gotDeleteID)
	require.Equal(t, "proj-1", h.authz.GotProjectID, "the project comes from the ServiceAccount, never from the caller")
	require.Equal(t, admin.PermissionWorkloadIdentityBindingDelete, h.authz.GotPermissionKey)
}

func TestServer_DeleteWorkloadIdentityBinding_DeniesCallerWithoutPermission(t *testing.T) {
	// Arrange
	h := newBindingHarness(newDenyAllPermissionChecker())
	h.bindings.stored = map[string]workloadidentity.Binding{"wib-1": {ID: "wib-1", ServiceAccountID: "sa-1"}}

	// Act
	_, err := h.server.DeleteWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), deleteBindingRequest("wib-1")))

	// Assert
	requireCode(t, err, connect.CodePermissionDenied)
	require.Empty(t, h.bindings.gotDeleteID)
}

func TestServer_DeleteWorkloadIdentityBinding_MapsMissingBindingToNotFound(t *testing.T) {
	// Arrange
	h := newBindingHarness(newAllowAllPermissionChecker())

	// Act
	_, err := h.server.DeleteWorkloadIdentityBinding(connecttest.WithRequest(t, context.Background(), deleteBindingRequest("missing")))

	// Assert
	requireCode(t, err, connect.CodeNotFound)
	require.Empty(t, h.bindings.gotDeleteID)
}
