package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

// mockGapServer covers the operator-callable RPCs that had no SDK method
// before this change (ListProjectServiceAccounts, ListAllUsers,
// GetTrustedSystemServiceByName, ListRegisteredServices) and the trusted-only
// GrantProjectAdminRole.
type mockGapServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	listProjectServiceAccounts    func(context.Context, *iamv1.ListProjectServiceAccountsRequest) (*iamv1.ListProjectServiceAccountsResponse, error)
	listAllUsers                  func(context.Context, *iamv1.ListAllUsersRequest) (*iamv1.ListUsersResponse, error)
	getTrustedSystemServiceByName func(context.Context, *iamv1.GetTrustedSystemServiceByNameRequest) (*iamv1.TrustedSystemService, error)
	listRegisteredServices        func(context.Context, *iamv1.ListRegisteredServicesRequest) (*iamv1.ListRegisteredServicesResponse, error)
	grantProjectAdminRole         func(context.Context, *iamv1.GrantProjectAdminRoleRequest) (*iamv1.RoleBinding, error)
}

func (m *mockGapServer) ListProjectServiceAccounts(ctx context.Context, req *iamv1.ListProjectServiceAccountsRequest) (*iamv1.ListProjectServiceAccountsResponse, error) {
	return m.listProjectServiceAccounts(ctx, req)
}

func (m *mockGapServer) ListAllUsers(ctx context.Context, req *iamv1.ListAllUsersRequest) (*iamv1.ListUsersResponse, error) {
	return m.listAllUsers(ctx, req)
}

func (m *mockGapServer) GetTrustedSystemServiceByName(ctx context.Context, req *iamv1.GetTrustedSystemServiceByNameRequest) (*iamv1.TrustedSystemService, error) {
	return m.getTrustedSystemServiceByName(ctx, req)
}

func (m *mockGapServer) ListRegisteredServices(ctx context.Context, req *iamv1.ListRegisteredServicesRequest) (*iamv1.ListRegisteredServicesResponse, error) {
	return m.listRegisteredServices(ctx, req)
}

func (m *mockGapServer) GrantProjectAdminRole(ctx context.Context, req *iamv1.GrantProjectAdminRoleRequest) (*iamv1.RoleBinding, error) {
	return m.grantProjectAdminRole(ctx, req)
}

func TestListProjectServiceAccounts_SendsProjectIDAndIteratesAllPages(t *testing.T) {
	// Arrange
	var gotProjectIDs []string
	mock := &mockGapServer{
		listProjectServiceAccounts: func(_ context.Context, req *iamv1.ListProjectServiceAccountsRequest) (*iamv1.ListProjectServiceAccountsResponse, error) {
			gotProjectIDs = append(gotProjectIDs, req.ProjectId)
			if req.PageToken == "" {
				return &iamv1.ListProjectServiceAccountsResponse{
					ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa1"}},
					NextPageToken:   "page2",
				}, nil
			}
			return &iamv1.ListProjectServiceAccountsResponse{ServiceAccounts: []*iamv1.ServiceAccount{{ServiceAccountId: "sa2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotIDs []string
	for sa, err := range client.ListProjectServiceAccounts(context.Background(), "proj-1") {
		if err != nil {
			t.Fatalf("ListProjectServiceAccounts: %v", err)
		}
		gotIDs = append(gotIDs, sa.ServiceAccountId)
	}

	// Assert
	if len(gotProjectIDs) != 2 || gotProjectIDs[0] != "proj-1" || gotProjectIDs[1] != "proj-1" {
		t.Errorf("server received project_ids %v, want [proj-1 proj-1]", gotProjectIDs)
	}
	if len(gotIDs) != 2 || gotIDs[0] != "sa1" || gotIDs[1] != "sa2" {
		t.Errorf("ListProjectServiceAccounts() = %v, want [sa1 sa2]", gotIDs)
	}
}

func TestListAllUsers_IteratesAllPages(t *testing.T) {
	// Arrange
	mock := &mockGapServer{
		listAllUsers: func(_ context.Context, req *iamv1.ListAllUsersRequest) (*iamv1.ListUsersResponse, error) {
			if req.PageToken == "" {
				return &iamv1.ListUsersResponse{Users: []*iamv1.User{{UserId: "u1", Email: "a@example.test"}}, NextPageToken: "page2"}, nil
			}
			return &iamv1.ListUsersResponse{Users: []*iamv1.User{{UserId: "u2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotIDs []string
	for u, err := range client.ListAllUsers(context.Background()) {
		if err != nil {
			t.Fatalf("ListAllUsers: %v", err)
		}
		gotIDs = append(gotIDs, u.UserId)
	}

	// Assert
	if len(gotIDs) != 2 || gotIDs[0] != "u1" || gotIDs[1] != "u2" {
		t.Errorf("ListAllUsers() = %v, want [u1 u2]", gotIDs)
	}
}

func TestGetTrustedSystemServiceByName_SendsServiceName(t *testing.T) {
	// Arrange
	var gotName string
	mock := &mockGapServer{
		getTrustedSystemServiceByName: func(_ context.Context, req *iamv1.GetTrustedSystemServiceByNameRequest) (*iamv1.TrustedSystemService, error) {
			gotName = req.ServiceName
			return &iamv1.TrustedSystemService{ServiceAccountId: "sa1", OperatorEndpoint: "http://svc:9000"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GetTrustedSystemServiceByName(context.Background(), "project")

	// Assert
	if err != nil {
		t.Fatalf("GetTrustedSystemServiceByName: %v", err)
	}
	if gotName != "project" {
		t.Errorf("server received service_name %q, want %q", gotName, "project")
	}
	if got.GetServiceAccountId() != "sa1" || got.GetOperatorEndpoint() != "http://svc:9000" {
		t.Errorf("GetTrustedSystemServiceByName() = %+v, want sa1 at http://svc:9000", got)
	}
}

func TestListRegisteredServices_ReturnsEveryService(t *testing.T) {
	// Arrange
	mock := &mockGapServer{
		listRegisteredServices: func(_ context.Context, _ *iamv1.ListRegisteredServicesRequest) (*iamv1.ListRegisteredServicesResponse, error) {
			return &iamv1.ListRegisteredServicesResponse{Services: []*iamv1.RegisteredService{
				{ServiceName: "project", OperatorEndpoint: "http://project:9000"},
				{ServiceName: "database", OperatorEndpoint: "http://database:9000"},
			}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.ListRegisteredServices(context.Background())

	// Assert
	if err != nil {
		t.Fatalf("ListRegisteredServices: %v", err)
	}
	if len(got) != 2 || got[0].GetServiceName() != "project" || got[1].GetServiceName() != "database" {
		t.Errorf("ListRegisteredServices() = %+v, want [project database]", got)
	}
}

func TestGrantProjectAdminRole_SendsProjectIDAndPrincipal(t *testing.T) {
	// Arrange
	var gotReq *iamv1.GrantProjectAdminRoleRequest
	mock := &mockGapServer{
		grantProjectAdminRole: func(_ context.Context, req *iamv1.GrantProjectAdminRoleRequest) (*iamv1.RoleBinding, error) {
			gotReq = req
			return &iamv1.RoleBinding{RoleBindingId: "rb1"}, nil
		},
	}
	client := newTestClient(t, mock)
	principal := &iamv1.Principal{PrincipalType: iamv1.PrincipalType_PRINCIPAL_TYPE_USER, PrincipalId: "user-1"}

	// Act
	got, err := client.GrantProjectAdminRole(context.Background(), "proj-1", principal)

	// Assert
	if err != nil {
		t.Fatalf("GrantProjectAdminRole: %v", err)
	}
	if gotReq.GetProjectId() != "proj-1" || gotReq.GetPrincipal().GetPrincipalId() != "user-1" {
		t.Errorf("server received %+v, want project proj-1 and principal user-1", gotReq)
	}
	if got.GetRoleBindingId() != "rb1" {
		t.Errorf("GrantProjectAdminRole() id = %q, want rb1", got.GetRoleBindingId())
	}
}

type mockProjectAgentGrantServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	grantRoleToProjectAgent func(context.Context, *iamv1.GrantRoleToProjectAgentRequest) (*iamv1.RoleBinding, error)
}

func (m *mockProjectAgentGrantServer) GrantRoleToProjectAgent(ctx context.Context, req *iamv1.GrantRoleToProjectAgentRequest) (*iamv1.RoleBinding, error) {
	return m.grantRoleToProjectAgent(ctx, req)
}

func TestGrantRoleToProjectAgent_SendsProjectIDAndRoleName(t *testing.T) {
	// Arrange
	var gotReq *iamv1.GrantRoleToProjectAgentRequest
	mock := &mockProjectAgentGrantServer{
		grantRoleToProjectAgent: func(_ context.Context, req *iamv1.GrantRoleToProjectAgentRequest) (*iamv1.RoleBinding, error) {
			gotReq = req
			return &iamv1.RoleBinding{RoleBindingId: "rb1"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GrantRoleToProjectAgent(context.Background(), "proj-1", "registry.repositories.puller")

	// Assert
	if err != nil {
		t.Fatalf("GrantRoleToProjectAgent: %v", err)
	}
	if gotReq.GetProjectId() != "proj-1" || gotReq.GetRoleName() != "registry.repositories.puller" {
		t.Errorf("request = %v, want project proj-1 and the puller role", gotReq)
	}
	if got.GetRoleBindingId() != "rb1" {
		t.Errorf("binding id = %q, want rb1", got.GetRoleBindingId())
	}
}
