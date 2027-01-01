package authz

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/pkg/rbac"
)

type fakeRevokedLister struct {
	clients []repo.RevokedMCPClient
	err     error
	calls   int
}

func (f *fakeRevokedLister) ListRevoked(context.Context) ([]repo.RevokedMCPClient, error) {
	f.calls++
	return f.clients, f.err
}

func TestService_ClientRevoked_matchesTheUserAndTheirClientOnly(t *testing.T) {
	lister := &fakeRevokedLister{clients: []repo.RevokedMCPClient{{UserID: "u-1", ClientID: "c-1"}}}
	s := &Service{now: time.Now}
	WithRevokedMCPClients(lister)(s)
	user := func(id string) rbac.Principal { return rbac.Principal{Type: rbac.PrincipalUser, ID: id} }

	cases := []struct {
		name      string
		principal rbac.Principal
		clientID  string
		want      bool
	}{
		{"the removed client", user("u-1"), "c-1", true},
		{"another client of the same user", user("u-1"), "c-2", false},
		{"the same client id for another user", user("u-2"), "c-1", false},
		{"no client", user("u-1"), "", false},
		{"a service account", rbac.Principal{Type: rbac.PrincipalServiceAccount, ID: "u-1"}, "c-1", false},
	}
	for _, tc := range cases {
		got, err := s.ClientRevoked(context.Background(), tc.principal, tc.clientID)
		if err != nil || got != tc.want {
			t.Errorf("%s: ClientRevoked = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	if lister.calls != 1 {
		t.Errorf("list calls = %d, want 1 within the TTL", lister.calls)
	}
}

func TestService_ClientRevoked_rereadsAfterTheTTLAndFailsClosed(t *testing.T) {
	now := time.Unix(1000, 0)
	lister := &fakeRevokedLister{}
	s := &Service{now: func() time.Time { return now }}
	WithRevokedMCPClients(lister)(s)
	principal := rbac.Principal{Type: rbac.PrincipalUser, ID: "u-1"}
	if revoked, err := s.ClientRevoked(context.Background(), principal, "c-1"); revoked || err != nil {
		t.Fatalf("ClientRevoked = %v, %v", revoked, err)
	}

	lister.clients = []repo.RevokedMCPClient{{UserID: "u-1", ClientID: "c-1"}}
	now = now.Add(revokedClientsTTL)
	if revoked, err := s.ClientRevoked(context.Background(), principal, "c-1"); !revoked || err != nil {
		t.Fatalf("after the TTL: ClientRevoked = %v, %v; want revoked", revoked, err)
	}

	lister.err = errors.New("database down")
	now = now.Add(revokedClientsTTL)
	if _, err := s.ClientRevoked(context.Background(), principal, "c-1"); err == nil {
		t.Fatal("a failed read must be an error, not an allow")
	}
}
