package admin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lon9/minerva/pkg/connecttest"

	"connectrpc.com/connect/v2"

	"github.com/lon9/minerva/db/repo"
	iamv1 "github.com/lon9/minerva/proto/paas/iam/v1"
	"github.com/lon9/minerva/services/iam/admin"
)

type fakeRevokedClients struct {
	revoked []repo.RevokedMCPClient
	err     error
}

func (f fakeRevokedClients) ListRevoked(context.Context) ([]repo.RevokedMCPClient, error) {
	return f.revoked, f.err
}

func revokedRequest(principalType string, pairs ...string) *iamv1.CheckRevokedMcpClientsRequest {
	msg := &iamv1.CheckRevokedMcpClientsRequest{}
	for i := 0; i+1 < len(pairs); i += 2 {
		msg.Clients = append(msg.Clients, &iamv1.UserMcpClient{UserId: pairs[i], ClientId: pairs[i+1]})
	}
	req := msg
	connecttest.Header(req).Set("X-Minerva-Principal-Type", principalType)
	connecttest.Header(req).Set("X-Minerva-Principal-Id", "sa-project")
	if principalType == "service_account" {
		connecttest.Header(req).Set("X-Minerva-Principal-Trusted-System-Service", "true")
		connecttest.Header(req).Set("X-Minerva-Principal-Service-Name", "project")
	}
	return req
}

func newRevokedServer(clients fakeRevokedClients) *admin.PlatformServer {
	return admin.NewPlatformServer(nil, nil, nil, nil, "", nil, nil, nil, nil, nil, admin.WithPlatformRevokedMCPClients(clients))
}

func TestPlatformServer_CheckRevokedMcpClients_returnsOnlyTheRemovedPairs(t *testing.T) {
	s := newRevokedServer(fakeRevokedClients{revoked: []repo.RevokedMCPClient{{UserID: "u-1", ClientID: "c-1"}, {UserID: "u-9", ClientID: "c-9"}}})

	resp, err := s.CheckRevokedMcpClients(connecttest.WithRequest(t, context.Background(), revokedRequest("service_account", "u-1", "c-1", "u-2", "c-1", "u-1", "c-2")))

	if err != nil {
		t.Fatalf("CheckRevokedMcpClients: %v", err)
	}
	got := resp.GetRevoked()
	if len(got) != 1 || got[0].GetUserId() != "u-1" || got[0].GetClientId() != "c-1" {
		t.Fatalf("revoked = %v, want u-1/c-1 only", got)
	}
}

func TestPlatformServer_CheckRevokedMcpClients_refusals(t *testing.T) {
	tooMany := make([]string, 2*501)
	cases := map[string]struct {
		clients fakeRevokedClients
		req     *iamv1.CheckRevokedMcpClientsRequest
		want    connect.Code
	}{
		"a user":           {req: revokedRequest("user"), want: connect.CodePermissionDenied},
		"over 500 clients": {req: revokedRequest("service_account", tooMany...), want: connect.CodeInvalidArgument},
		"the store fails":  {clients: fakeRevokedClients{err: errors.New("database down")}, req: revokedRequest("service_account", "u-1", "c-1"), want: connect.CodeInternal},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := newRevokedServer(tc.clients).CheckRevokedMcpClients(connecttest.WithRequest(t, context.Background(), tc.req))

			if connect.CodeOf(err) != tc.want {
				t.Fatalf("code = %v (%v), want %v", connect.CodeOf(err), err, tc.want)
			}
		})
	}
}
