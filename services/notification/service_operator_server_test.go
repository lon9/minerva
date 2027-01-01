package notification

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	serviceoperatorv1 "github.com/lon9/minerva/proto/paas/serviceoperator/v1"
	"github.com/lon9/minerva/proto/paas/serviceoperator/v1/serviceoperatorv1connect"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

// fakeFanoutRoleGranter records the last GrantRoleToServiceGroup call this test
// made and returns the response/error it was told to.
type fakeFanoutRoleGranter struct {
	gotProjectID string
	gotRole      string
	calls        int
	resp         *iamv1.RoleBinding
	err          error
}

func (f *fakeFanoutRoleGranter) GrantRoleToServiceGroup(_ context.Context, in *iamv1.GrantRoleToServiceGroupRequest, _ ...grpc.CallOption) (*iamv1.RoleBinding, error) {
	f.calls++
	f.gotProjectID = in.GetProjectId()
	f.gotRole = in.GetRoleName()
	if f.err != nil {
		return nil, f.err
	}
	if f.resp != nil {
		return f.resp, nil
	}
	return &iamv1.RoleBinding{RoleBindingId: "rb-1", ProjectId: in.GetProjectId(), RoleId: "role-security-reviewer"}, nil
}

// newTrustedSystemServiceRequest builds an OnProjectServiceEnabled call from
// Project Service's own trusted ServiceAccount (ADR-0030's caller).
func newTrustedSystemServiceRequest(projectID string) *serviceoperatorv1.OnProjectServiceEnabledRequest {
	req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: projectID}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestServiceOperatorServer_ImplementsTheServiceOperatorServiceHandler(t *testing.T) {
	var _ serviceoperatorv1connect.ServiceOperatorServiceHandler = NewServiceOperatorServer(&fakeFanoutRoleGranter{}, &fakeProjectNotificationDeleter{})
}

func TestDescribeCatalog_ReturnsThePermissionSpecsAtTheirRegisteredTier(t *testing.T) {
	// Arrange: mirrors services/project/service_operator_server_test.go's own
	// coverage of DescribeCatalog - Notification Service now registers a
	// permission_key of its own (permissions.go), unlike before when this RPC
	// was Unimplemented.
	server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, &fakeProjectNotificationDeleter{})
	req := newOperatorRequest(&serviceoperatorv1.DescribeCatalogRequest{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	want := map[string]serviceoperatorv1.PermissionTier{
		PermissionNotificationsReceive: serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
		PermissionDestinationsCreate:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		PermissionDestinationsUpdate:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		PermissionDestinationsDelete:   serviceoperatorv1.PermissionTier_PERMISSION_TIER_WRITER,
		PermissionDestinationsRead:     serviceoperatorv1.PermissionTier_PERMISSION_TIER_READER,
	}
	if len(resp.GetPermissions()) != len(want) {
		t.Fatalf("DescribeCatalog permissions = %v, want exactly %d", resp.GetPermissions(), len(want))
	}
	for _, got := range resp.GetPermissions() {
		tier, ok := want[got.GetKey()]
		if !ok || got.GetTier() != tier {
			t.Fatalf("permission %q tier %v, want one of %v", got.GetKey(), got.GetTier(), want)
		}
	}
	if len(resp.GetPredefinedRoles()) != 0 {
		t.Fatalf("DescribeCatalog predefined roles = %v, want none", resp.GetPredefinedRoles())
	}
}

func TestDescribeCatalog_RejectsACallerThatIsNeitherAnOperatorNorATrustedSystemService(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, &fakeProjectNotificationDeleter{})
	req := &serviceoperatorv1.DescribeCatalogRequest{}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")

	// Act
	_, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), req))

	// Assert
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("DescribeCatalog code = %v, want CodePermissionDenied", connect.CodeOf(err))
	}
}

// newOperatorRequest builds a DescribeCatalog call from a Platform Operator
// (ADR-0049), mirroring withOperator's headers for a request type that isn't
// generic over T the way withOperator is.
func newOperatorRequest(msg *serviceoperatorv1.DescribeCatalogRequest) *serviceoperatorv1.DescribeCatalogRequest {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "operator-1")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalOperator, "true")
	return req
}

func TestOnProjectServiceEnabled_GrantsTheFanoutRoleForTheGivenProject(t *testing.T) {
	// Arrange
	granter := &fakeFanoutRoleGranter{}
	server := NewServiceOperatorServer(granter, &fakeProjectNotificationDeleter{})

	// Act
	resp, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), newTrustedSystemServiceRequest("proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectServiceEnabled: %v", err)
	}
	if resp == nil {
		t.Fatal("OnProjectServiceEnabled returned a nil response")
	}
	if granter.calls != 1 {
		t.Fatalf("GrantRoleToServiceGroup calls = %d, want 1", granter.calls)
	}
	if granter.gotProjectID != "proj-1" {
		t.Fatalf("GrantRoleToServiceGroup project_id = %q, want %q", granter.gotProjectID, "proj-1")
	}
	if granter.gotRole != "iam.security.reviewer" {
		t.Fatalf("GrantRoleToServiceGroup role = %q, want iam.security.reviewer", granter.gotRole)
	}
}

func TestOnProjectServiceEnabled_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	granter := &fakeFanoutRoleGranter{}
	server := NewServiceOperatorServer(granter, &fakeProjectNotificationDeleter{})

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), newTrustedSystemServiceRequest("")))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want CodeInvalidArgument", connect.CodeOf(err))
	}
	if granter.calls != 0 {
		t.Fatalf("GrantRoleToServiceGroup calls = %d, want 0 (validated before the grant call)", granter.calls)
	}
}

func TestOnProjectServiceEnabled_DeniesCallersWithoutAPlatformStatusClaim(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"operator is not a trusted system service", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "operator-1",
			forwardauth.HeaderPrincipalOperator: "true",
		}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			granter := &fakeFanoutRoleGranter{}
			server := NewServiceOperatorServer(granter, &fakeProjectNotificationDeleter{})
			req := &serviceoperatorv1.OnProjectServiceEnabledRequest{ProjectId: "proj-1"}
			for k, v := range tc.headers {
				connecttest.Header(req).Set(k, v)
			}

			// Act
			_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if granter.calls != 0 {
				t.Fatalf("GrantRoleToServiceGroup calls = %d, want 0 (denied before the grant call)", granter.calls)
			}
		})
	}
}

func TestOnProjectServiceEnabled_ReturnsAnErrorWhenTheGrantFails(t *testing.T) {
	// Arrange
	wantErr := errors.New("iam admin unavailable")
	granter := &fakeFanoutRoleGranter{err: wantErr}
	server := NewServiceOperatorServer(granter, &fakeProjectNotificationDeleter{})

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), newTrustedSystemServiceRequest("proj-1")))

	// Assert
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want it to wrap %v", err, wantErr)
	}
}

// TestOnProjectServiceEnabled_TreatsAnAlreadyGrantedRoleBindingAsSuccess
// covers the internal Project bootstrap trigger (ADR-0057):
// EnableCoreServicesForInternalProject calls OnProjectServiceEnabled with
// the same fixed project_id every time it runs, so a second (or later) call
// finds the RoleBinding IAM already created on the first one. IAM's
// GrantRoleToServiceGroup surfaces that as codes.AlreadyExists
// (services/iam/admin/connect_server.go maps repo.ErrRoleBindingAlreadyExists
// to connect.CodeAlreadyExists, which grpc-go's client re-surfaces as
// codes.AlreadyExists) - OnProjectServiceEnabled's job is "ensure the
// RoleBinding exists", which AlreadyExists already satisfies.
func TestOnProjectServiceEnabled_TreatsAnAlreadyGrantedRoleBindingAsSuccess(t *testing.T) {
	// Arrange
	granter := &fakeFanoutRoleGranter{err: status.Error(codes.AlreadyExists, "repo: role binding already exists")}
	server := NewServiceOperatorServer(granter, &fakeProjectNotificationDeleter{})

	// Act
	resp, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), newTrustedSystemServiceRequest("proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectServiceEnabled: %v, want nil (AlreadyExists is treated as success)", err)
	}
	if resp == nil {
		t.Fatal("OnProjectServiceEnabled returned a nil response")
	}
}

// TestOnProjectServiceEnabled_StillFailsOnOtherGrantErrors guards against
// over-broadening the AlreadyExists tolerance above: any other failure (e.g.
// the "iam.security.reviewer" role not yet seeded, ErrSecurityReviewerRoleNotSeeded
// surfaced as FailedPrecondition) must still be reported, not swallowed.
func TestOnProjectServiceEnabled_StillFailsOnOtherGrantErrors(t *testing.T) {
	// Arrange
	granter := &fakeFanoutRoleGranter{err: status.Error(codes.FailedPrecondition, "role not seeded")}
	server := NewServiceOperatorServer(granter, &fakeProjectNotificationDeleter{})

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), newTrustedSystemServiceRequest("proj-1")))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v, want CodeInternal", connect.CodeOf(err))
	}
}

func TestNewServiceOperatorServer_DefaultsANilGranterToAnExplicitError(t *testing.T) {
	// Arrange: a notification-worker instance brought up before its IAM
	// credentials are wired (NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR
	// unset) must fail this call loudly, not silently succeed while granting
	// nothing.
	server := NewServiceOperatorServer(nil, &fakeProjectNotificationDeleter{})

	// Act
	_, err := server.OnProjectServiceEnabled(connecttest.WithRequest(t, context.Background(), newTrustedSystemServiceRequest("proj-1")))

	// Assert
	if connect.CodeOf(err) != connect.CodeInternal {
		t.Fatalf("code = %v (err %v), want CodeInternal", connect.CodeOf(err), err)
	}
}

func TestDescribeCatalog_DeclaresAlwaysOnLifecycleWithHardIAMDependency(t *testing.T) {
	// Arrange
	server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, &fakeProjectNotificationDeleter{})

	// Act
	resp, err := server.DescribeCatalog(connecttest.WithRequest(t, context.Background(), newOperatorRequest(&serviceoperatorv1.DescribeCatalogRequest{})))

	// Assert
	if err != nil {
		t.Fatalf("DescribeCatalog: %v", err)
	}
	lifecycle := resp.GetLifecycle()
	if lifecycle.GetDescription() == "" {
		t.Error("the service must declare the description the Services page shows")
	}
	if lifecycle.GetEnablement() != serviceoperatorv1.Enablement_ENABLEMENT_ALWAYS_ON {
		t.Errorf("enablement = %v, want ENABLEMENT_ALWAYS_ON", lifecycle.GetEnablement())
	}
	deps := lifecycle.GetDependsOn()
	if len(deps) != 1 || deps[0].GetServiceName() != "iam" || deps[0].GetKind() != serviceoperatorv1.ServiceDependency_KIND_HARD {
		t.Errorf("depends_on = %v, want [iam HARD]", deps)
	}
	if !lifecycle.GetHandlesProjectDeletion() {
		t.Error("handles_project_deletion = false, want true (Project deletion cascade must call OnProjectDeleted)")
	}
	if got := lifecycle.GetGrantableRoles(); len(got) != 1 || got[0] != "iam.security.reviewer" {
		t.Errorf("grantable_roles = %v, want [iam.security.reviewer] (IAM rejects a grant the service did not declare)", got)
	}
}

// fakeProjectNotificationDeleter records the project IDs it was asked to
// delete and returns the error it was told to.
type fakeProjectNotificationDeleter struct {
	gotProjectIDs []string
	err           error
}

func (f *fakeProjectNotificationDeleter) DeleteByProjectID(_ context.Context, projectID string) (int64, error) {
	f.gotProjectIDs = append(f.gotProjectIDs, projectID)
	return 0, f.err
}

func newOnProjectDeletedRequest(projectID string) *serviceoperatorv1.OnProjectDeletedRequest {
	req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: projectID}
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "service_account")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "project-service-sa")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalTrustedSystemService, "true")
	return req
}

func TestOnProjectDeleted_DeletesTheProjectsNotificationsAndReportsDone(t *testing.T) {
	// Arrange
	deleter := &fakeProjectNotificationDeleter{}
	server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, deleter)

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), newOnProjectDeletedRequest("proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v", err)
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_DONE {
		t.Fatalf("status = %v, want STATUS_DONE", resp.GetStatus())
	}
	if len(deleter.gotProjectIDs) != 1 || deleter.gotProjectIDs[0] != "proj-1" {
		t.Fatalf("deleted project IDs = %v, want [proj-1]", deleter.gotProjectIDs)
	}
}

func TestOnProjectDeleted_ReportsFailedWithTheReasonWhenTheDeleteFails(t *testing.T) {
	// Arrange: the cascade driver records the reason on the task and retries
	// with backoff, so a failed delete is a STATUS_FAILED response, not an RPC
	// error (mirrors IAM's OnProjectDeleted).
	deleter := &fakeProjectNotificationDeleter{err: errors.New("postgres unavailable")}
	server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, deleter)

	// Act
	resp, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), newOnProjectDeletedRequest("proj-1")))

	// Assert
	if err != nil {
		t.Fatalf("OnProjectDeleted: %v, want a FAILED response rather than an RPC error", err)
	}
	if resp.GetStatus() != serviceoperatorv1.OnProjectDeletedResponse_STATUS_FAILED {
		t.Fatalf("status = %v, want STATUS_FAILED", resp.GetStatus())
	}
	if !strings.Contains(resp.GetReason(), "postgres unavailable") {
		t.Fatalf("reason = %q, want it to carry the delete error", resp.GetReason())
	}
}

func TestOnProjectDeleted_RejectsAnEmptyProjectID(t *testing.T) {
	// Arrange
	deleter := &fakeProjectNotificationDeleter{}
	server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, deleter)

	// Act
	_, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), newOnProjectDeletedRequest("")))

	// Assert
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("code = %v, want CodeInvalidArgument", connect.CodeOf(err))
	}
	if len(deleter.gotProjectIDs) != 0 {
		t.Fatalf("deleted project IDs = %v, want none (validated before the delete)", deleter.gotProjectIDs)
	}
}

func TestOnProjectDeleted_DeniesCallersThatAreNotATrustedSystemService(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    connect.Code
	}{
		{"plain user", map[string]string{forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "user-1"}, connect.CodePermissionDenied},
		{"operator must go through Project Service's retry, not straight here", map[string]string{
			forwardauth.HeaderPrincipalType: "user", forwardauth.HeaderPrincipalID: "operator-1",
			forwardauth.HeaderPrincipalOperator: "true",
		}, connect.CodePermissionDenied},
		{"tenant service account", map[string]string{forwardauth.HeaderPrincipalType: "service_account", forwardauth.HeaderPrincipalID: "tenant-sa"}, connect.CodePermissionDenied},
		{"no principal headers", map[string]string{}, connect.CodeUnauthenticated},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			deleter := &fakeProjectNotificationDeleter{}
			server := NewServiceOperatorServer(&fakeFanoutRoleGranter{}, deleter)
			req := &serviceoperatorv1.OnProjectDeletedRequest{ProjectId: "proj-1"}
			for k, v := range tc.headers {
				connecttest.Header(req).Set(k, v)
			}

			// Act
			_, err := server.OnProjectDeleted(connecttest.WithRequest(t, context.Background(), req))

			// Assert
			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v, want %v (err: %v)", connect.CodeOf(err), tc.want, err)
			}
			if len(deleter.gotProjectIDs) != 0 {
				t.Fatalf("deleted project IDs = %v, want none (denied before the delete)", deleter.gotProjectIDs)
			}
		})
	}
}
