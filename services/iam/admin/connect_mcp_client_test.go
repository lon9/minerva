package admin_test

import (
	"context"
	"testing"
	"time"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
	"github.com/lon9/minerva/services/iam/authz/forwardauth"
)

type fakeMCPClientService struct {
	clients []repo.MCPClient
	deleted []string
	err     error
}

func (f *fakeMCPClientService) List(_ context.Context, userID string) ([]repo.MCPClient, error) {
	f.deleted = append(f.deleted, "list "+userID)
	return f.clients, f.err
}

func (f *fakeMCPClientService) Delete(_ context.Context, userID, clientID string) error {
	f.deleted = append(f.deleted, userID+" "+clientID)
	return f.err
}

func mcpServer(service *fakeMCPClientService) *admin.Server {
	return admin.NewServer(nil, nil, nil, nil, nil, nil, nil, nil, nil, admin.WithMCPClients(service))
}

func asUser[T any](msg *T) *T {
	req := msg
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalType, "user")
	connecttest.Header(req).Set(forwardauth.HeaderPrincipalID, "user-1")
	return req
}

func TestServer_ListMcpClients(t *testing.T) {
	consented := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	service := &fakeMCPClientService{clients: []repo.MCPClient{{ClientID: "c-1", Name: "Agent", ConsentedAt: &consented}}}

	res, err := mcpServer(service).ListMcpClients(connecttest.WithRequest(t, context.Background(), asUser(&iamv1.ListMcpClientsRequest{})))

	if err != nil {
		t.Fatalf("ListMcpClients: %v", err)
	}
	got := res.GetMcpClients()
	if len(got) != 1 || got[0].GetClientId() != "c-1" || got[0].GetName() != "Agent" ||
		!got[0].GetConsentTime().AsTime().Equal(consented) || got[0].GetLastUseTime() != nil {
		t.Fatalf("clients = %v", got)
	}
	if service.deleted[0] != "list user-1" {
		t.Errorf("listed for %q, want the caller", service.deleted[0])
	}
}

func TestServer_DeleteMcpClient(t *testing.T) {
	cases := map[string]struct {
		clientID string
		err      error
		want     connect.Code
	}{
		"deleted":          {"c-1", nil, 0},
		"not the caller's": {"c-2", repo.ErrNotFound, connect.CodeNotFound},
		"no id":            {"", nil, connect.CodeInvalidArgument},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			service := &fakeMCPClientService{err: tc.err}

			_, err := mcpServer(service).DeleteMcpClient(connecttest.WithRequest(t, context.Background(), asUser(&iamv1.DeleteMcpClientRequest{ClientId: tc.clientID})))

			if tc.want == 0 {
				if err != nil {
					t.Fatalf("DeleteMcpClient: %v", err)
				}
				if service.deleted[0] != "user-1 c-1" {
					t.Errorf("deleted = %v", service.deleted)
				}
				return
			}
			if connect.CodeOf(err) != tc.want {
				t.Errorf("code = %v, want %v", connect.CodeOf(err), tc.want)
			}
		})
	}
}

func TestServer_McpClientRPCsNeedACaller(t *testing.T) {
	_, err := mcpServer(&fakeMCPClientService{}).ListMcpClients(context.Background(), &iamv1.ListMcpClientsRequest{})

	if err == nil {
		t.Fatal("want a refusal without ForwardAuth's headers")
	}
}
