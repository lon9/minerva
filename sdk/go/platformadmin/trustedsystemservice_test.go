package platformadmin_test

import (
	"context"
	"testing"

	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
)

type mockTrustedSystemServiceServer struct {
	iamv1.UnimplementedIamPlatformAdminServiceServer
	registerTrustedSystemService     func(context.Context, *iamv1.RegisterTrustedSystemServiceRequest) (*iamv1.RegisterTrustedSystemServiceResponse, error)
	revokeTrustedSystemService       func(context.Context, *iamv1.RevokeTrustedSystemServiceRequest) (*iamv1.RevokeTrustedSystemServiceResponse, error)
	listTrustedSystemServices        func(context.Context, *iamv1.ListTrustedSystemServicesRequest) (*iamv1.ListTrustedSystemServicesResponse, error)
	grantRoleToServiceGroup          func(context.Context, *iamv1.GrantRoleToServiceGroupRequest) (*iamv1.RoleBinding, error)
	joinServiceGroup                 func(context.Context, *iamv1.JoinServiceGroupRequest) (*iamv1.JoinServiceGroupResponse, error)
	leaveServiceGroup                func(context.Context, *iamv1.LeaveServiceGroupRequest) (*iamv1.LeaveServiceGroupResponse, error)
	setOperatorNotificationRecipient func(context.Context, *iamv1.SetOperatorNotificationRecipientRequest) (*iamv1.SetOperatorNotificationRecipientResponse, error)
}

func (m *mockTrustedSystemServiceServer) SetOperatorNotificationRecipient(ctx context.Context, req *iamv1.SetOperatorNotificationRecipientRequest) (*iamv1.SetOperatorNotificationRecipientResponse, error) {
	return m.setOperatorNotificationRecipient(ctx, req)
}

func (m *mockTrustedSystemServiceServer) RegisterTrustedSystemService(ctx context.Context, req *iamv1.RegisterTrustedSystemServiceRequest) (*iamv1.RegisterTrustedSystemServiceResponse, error) {
	return m.registerTrustedSystemService(ctx, req)
}

func (m *mockTrustedSystemServiceServer) RevokeTrustedSystemService(ctx context.Context, req *iamv1.RevokeTrustedSystemServiceRequest) (*iamv1.RevokeTrustedSystemServiceResponse, error) {
	return m.revokeTrustedSystemService(ctx, req)
}

func (m *mockTrustedSystemServiceServer) ListTrustedSystemServices(ctx context.Context, req *iamv1.ListTrustedSystemServicesRequest) (*iamv1.ListTrustedSystemServicesResponse, error) {
	return m.listTrustedSystemServices(ctx, req)
}

func (m *mockTrustedSystemServiceServer) GrantRoleToServiceGroup(ctx context.Context, req *iamv1.GrantRoleToServiceGroupRequest) (*iamv1.RoleBinding, error) {
	return m.grantRoleToServiceGroup(ctx, req)
}

func TestRegisterTrustedSystemService_SendsServiceAccountID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RegisterTrustedSystemServiceRequest
	mock := &mockTrustedSystemServiceServer{
		registerTrustedSystemService: func(_ context.Context, req *iamv1.RegisterTrustedSystemServiceRequest) (*iamv1.RegisterTrustedSystemServiceResponse, error) {
			gotReq = req
			return &iamv1.RegisterTrustedSystemServiceResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RegisterTrustedSystemService(context.Background(), "sa1", "", "", "")

	// Assert
	if err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	if gotReq.ServiceAccountId != "sa1" {
		t.Errorf("server received ServiceAccountId = %q, want %q", gotReq.ServiceAccountId, "sa1")
	}
}

func TestRegisterTrustedSystemService_SendsServiceNameEndpointAndServiceGroup(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RegisterTrustedSystemServiceRequest
	mock := &mockTrustedSystemServiceServer{
		registerTrustedSystemService: func(_ context.Context, req *iamv1.RegisterTrustedSystemServiceRequest) (*iamv1.RegisterTrustedSystemServiceResponse, error) {
			gotReq = req
			return &iamv1.RegisterTrustedSystemServiceResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RegisterTrustedSystemService(context.Background(), "sa1", "orchestrator", "orchestrator:9000", "orchestrator")

	// Assert
	if err != nil {
		t.Fatalf("RegisterTrustedSystemService: %v", err)
	}
	if gotReq.ServiceName != "orchestrator" || gotReq.OperatorEndpoint != "orchestrator:9000" || gotReq.ServiceGroup != "orchestrator" {
		t.Errorf("server received %+v, want service_name/operator_endpoint/service_group set", gotReq)
	}
}

func TestRevokeTrustedSystemService_SendsServiceAccountID(t *testing.T) {
	// Arrange
	var gotReq *iamv1.RevokeTrustedSystemServiceRequest
	mock := &mockTrustedSystemServiceServer{
		revokeTrustedSystemService: func(_ context.Context, req *iamv1.RevokeTrustedSystemServiceRequest) (*iamv1.RevokeTrustedSystemServiceResponse, error) {
			gotReq = req
			return &iamv1.RevokeTrustedSystemServiceResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.RevokeTrustedSystemService(context.Background(), "sa1")

	// Assert
	if err != nil {
		t.Fatalf("RevokeTrustedSystemService: %v", err)
	}
	if gotReq.ServiceAccountId != "sa1" {
		t.Errorf("server received ServiceAccountId = %q, want %q", gotReq.ServiceAccountId, "sa1")
	}
}

func TestListTrustedSystemServices_IteratesAllPages(t *testing.T) {
	// Arrange
	calls := 0
	mock := &mockTrustedSystemServiceServer{
		listTrustedSystemServices: func(_ context.Context, req *iamv1.ListTrustedSystemServicesRequest) (*iamv1.ListTrustedSystemServicesResponse, error) {
			calls++
			if req.PageToken == "" {
				return &iamv1.ListTrustedSystemServicesResponse{
					TrustedSystemServices: []*iamv1.TrustedSystemService{{ServiceAccountId: "sa1"}},
					NextPageToken:         "page2",
				}, nil
			}
			return &iamv1.ListTrustedSystemServicesResponse{TrustedSystemServices: []*iamv1.TrustedSystemService{{ServiceAccountId: "sa2"}}}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	var gotIDs []string
	for tss, err := range client.ListTrustedSystemServices(context.Background()) {
		if err != nil {
			t.Fatalf("ListTrustedSystemServices: %v", err)
		}
		gotIDs = append(gotIDs, tss.ServiceAccountId)
	}

	// Assert
	if calls != 2 {
		t.Errorf("server called %d times, want 2 (one per page)", calls)
	}
	if len(gotIDs) != 2 || gotIDs[0] != "sa1" || gotIDs[1] != "sa2" {
		t.Errorf("ListTrustedSystemServices() = %v, want [sa1 sa2]", gotIDs)
	}
}

func TestGrantRoleToServiceGroup_SendsProjectIDAndRoleName(t *testing.T) {
	// Arrange
	var gotReq *iamv1.GrantRoleToServiceGroupRequest
	mock := &mockTrustedSystemServiceServer{
		grantRoleToServiceGroup: func(_ context.Context, req *iamv1.GrantRoleToServiceGroupRequest) (*iamv1.RoleBinding, error) {
			gotReq = req
			return &iamv1.RoleBinding{RoleBindingId: "rb1"}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	got, err := client.GrantRoleToServiceGroup(context.Background(), "p1", "storage.data.writer")

	// Assert
	if err != nil {
		t.Fatalf("GrantRoleToServiceGroup: %v", err)
	}
	if gotReq.ProjectId != "p1" || gotReq.RoleName != "storage.data.writer" {
		t.Errorf("server received %+v, want ProjectId=p1 RoleName=storage.data.writer", gotReq)
	}
	if got.RoleBindingId != "rb1" {
		t.Errorf("GrantRoleToServiceGroup().Id = %q, want %q", got.RoleBindingId, "rb1")
	}
}

func TestSetOperatorNotificationRecipient_SendsServiceAccountIDAndFlag(t *testing.T) {
	// Arrange
	var gotReq *iamv1.SetOperatorNotificationRecipientRequest
	mock := &mockTrustedSystemServiceServer{
		setOperatorNotificationRecipient: func(_ context.Context, req *iamv1.SetOperatorNotificationRecipientRequest) (*iamv1.SetOperatorNotificationRecipientResponse, error) {
			gotReq = req
			return &iamv1.SetOperatorNotificationRecipientResponse{}, nil
		},
	}
	client := newTestClient(t, mock)

	// Act
	err := client.SetOperatorNotificationRecipient(context.Background(), "sa1", true)

	// Assert
	if err != nil {
		t.Fatalf("SetOperatorNotificationRecipient: %v", err)
	}
	if gotReq.ServiceAccountId != "sa1" || !gotReq.Receives {
		t.Errorf("server received %+v, want sa1 / receives=true", gotReq)
	}
}

func (m *mockTrustedSystemServiceServer) JoinServiceGroup(ctx context.Context, req *iamv1.JoinServiceGroupRequest) (*iamv1.JoinServiceGroupResponse, error) {
	return m.joinServiceGroup(ctx, req)
}

func (m *mockTrustedSystemServiceServer) LeaveServiceGroup(ctx context.Context, req *iamv1.LeaveServiceGroupRequest) (*iamv1.LeaveServiceGroupResponse, error) {
	return m.leaveServiceGroup(ctx, req)
}

func TestJoinServiceGroup_SendsTheAccountAndTheService(t *testing.T) {
	// Arrange
	var got *iamv1.JoinServiceGroupRequest
	client := newTestClient(t, &mockTrustedSystemServiceServer{
		joinServiceGroup: func(_ context.Context, req *iamv1.JoinServiceGroupRequest) (*iamv1.JoinServiceGroupResponse, error) {
			got = req
			return &iamv1.JoinServiceGroupResponse{}, nil
		},
	})

	// Act
	err := client.JoinServiceGroup(context.Background(), "sa1", "registry")

	// Assert
	if err != nil {
		t.Fatalf("JoinServiceGroup: %v", err)
	}
	if got.GetServiceAccountId() != "sa1" || got.GetService() != "registry" {
		t.Errorf("server received %v, want sa1/registry", got)
	}
}

func TestLeaveServiceGroup_SendsTheAccountAndTheService(t *testing.T) {
	// Arrange
	var got *iamv1.LeaveServiceGroupRequest
	client := newTestClient(t, &mockTrustedSystemServiceServer{
		leaveServiceGroup: func(_ context.Context, req *iamv1.LeaveServiceGroupRequest) (*iamv1.LeaveServiceGroupResponse, error) {
			got = req
			return &iamv1.LeaveServiceGroupResponse{}, nil
		},
	})

	// Act
	err := client.LeaveServiceGroup(context.Background(), "sa1", "registry")

	// Assert
	if err != nil {
		t.Fatalf("LeaveServiceGroup: %v", err)
	}
	if got.GetServiceAccountId() != "sa1" || got.GetService() != "registry" {
		t.Errorf("server received %v, want sa1/registry", got)
	}
}
