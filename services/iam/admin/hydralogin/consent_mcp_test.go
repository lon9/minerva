package hydralogin_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const consentURL = "/iam/consent?consent_challenge=c-1"

func mcpHydra(requested ...string) *fakeHydraAdmin {
	return &fakeHydraAdmin{
		consentScope:            requested,
		consentClientID:         "client-1",
		consentSubject:          "user-1",
		consentClientAudience:   []string{"minerva-mcp"},
		consentClientName:       "MCP <Adapter>",
		consentAcceptRedirectTo: "https://minerva.example/oauth2/auth?resume=1",
		consentRejectRedirectTo: "https://minerva.example/oauth2/auth?denied=1",
	}
}

func decide(t *testing.T, hydra *fakeHydraAdmin, access string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"consent_challenge": {"c-1"}, "access": {access}}
	req := httptest.NewRequest(http.MethodPost, "https://minerva.example/iam/consent", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range header {
		req.Header[k] = v
	}
	rec := httptest.NewRecorder()
	(&hydralogin.ConsentHandler{Hydra: hydra, MCPClients: &fakeClaimer{}}).ServeHTTP(rec, req)
	return rec
}

func TestConsentHandler_asksBeforeGrantingAnMCPClient(t *testing.T) {
	hydra := mcpHydra("openid", "mcp:read", "mcp:write", "offline_access")
	rec := httptest.NewRecorder()

	(&hydralogin.ConsentHandler{Hydra: hydra, MCPClients: &fakeClaimer{}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, consentURL, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if hydra.gotConsentAcceptChallenge != "" {
		t.Fatal("consent was accepted without asking")
	}
	body := rec.Body.String()
	for _, want := range []string{`value="c-1"`, `value="read" checked`, `value="write"`, `value="deny"`, "MCP &lt;Adapter&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q, want the page unframeable", csp)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestConsentHandler_grantsWhatTheUserChose(t *testing.T) {
	all := []string{"openid", "offline_access", "mcp:read", "mcp:write"}
	cases := []struct {
		name      string
		requested []string
		access    string
		want      []string
	}{
		{"read only", all, "read", []string{"openid", "offline_access", "mcp:read"}},
		{"read and write", all, "write", []string{"openid", "offline_access", "mcp:read", "mcp:write"}},
		{"a client that asked for no MCP scope gets the choice", []string{"offline_access"}, "write", []string{"offline_access", "mcp:read", "mcp:write"}},
		{"a client that asked only to read cannot be given write", []string{"mcp:read"}, "write", []string{"mcp:read"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hydra := mcpHydra(tc.requested...)

			rec := decide(t, hydra, tc.access, nil)

			if rec.Code != http.StatusSeeOther {
				t.Fatalf("status = %d, want %d", rec.Code, http.StatusSeeOther)
			}
			if !reflect.DeepEqual(hydra.gotGrantedScope, tc.want) {
				t.Errorf("granted scope = %v, want %v", hydra.gotGrantedScope, tc.want)
			}
			if want := []string{"minerva-mcp"}; !reflect.DeepEqual(hydra.gotGrantedAudience, want) {
				t.Errorf("granted audience = %v, want %v", hydra.gotGrantedAudience, want)
			}
		})
	}
}

func TestConsentHandler_denyRejectsTheRequest(t *testing.T) {
	hydra := mcpHydra("mcp:read")

	rec := decide(t, hydra, "deny", nil)

	if got := rec.Header().Get("Location"); got != "https://minerva.example/oauth2/auth?denied=1" {
		t.Fatalf("Location = %q", got)
	}
	if hydra.gotRejectChallenge != "c-1" || hydra.gotConsentAcceptChallenge != "" {
		t.Errorf("rejected %q, accepted %q", hydra.gotRejectChallenge, hydra.gotConsentAcceptChallenge)
	}
}

func TestConsentHandler_refusesBadDecisions(t *testing.T) {
	cases := []struct {
		name   string
		hydra  *fakeHydraAdmin
		access string
		header http.Header
	}{
		{"an unknown choice", mcpHydra("mcp:read"), "everything", nil},
		{"a cross-site form post", mcpHydra("mcp:read"), "write", http.Header{"Sec-Fetch-Site": {"cross-site"}}},
		{"a post for a first-party client", &fakeHydraAdmin{consentScope: []string{"openid"}}, "write", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := decide(t, tc.hydra, tc.access, tc.header)

			if rec.Code < 400 {
				t.Errorf("status = %d, want an error", rec.Code)
			}
			if tc.hydra.gotConsentAcceptChallenge != "" {
				t.Error("consent was accepted")
			}
		})
	}
}

func TestConsentHandler_showsThatTheClientIsUnverifiedAndWhereItReturnsTo(t *testing.T) {
	hydra := mcpHydra("mcp:read")
	hydra.consentRedirectURIs = []string{"http://127.0.0.1:5555/cb", "evil<app>://cb"}
	rec := httptest.NewRecorder()

	(&hydralogin.ConsentHandler{Hydra: hydra, MCPClients: &fakeClaimer{}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, consentURL, nil))

	body := rec.Body.String()
	for _, want := range []string{"Unverified client", "http://127.0.0.1:5555/cb", "evil&lt;app&gt;://cb"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

type fakeClaimer struct {
	claimed []string
	limit   int
	err     error
}

func (f *fakeClaimer) Claim(_ context.Context, clientID, userID string, limit int) error {
	f.claimed = append(f.claimed, clientID+" "+userID)
	f.limit = limit
	return f.err
}

func claimDecision(t *testing.T, claimer *fakeClaimer, hydra *fakeHydraAdmin, access string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{"consent_challenge": {"c-1"}, "access": {access}}
	req := httptest.NewRequest(http.MethodPost, "https://minerva.example/iam/consent", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	(&hydralogin.ConsentHandler{Hydra: hydra, MCPClients: claimer}).ServeHTTP(rec, req)
	return rec
}

func claimHydra() *fakeHydraAdmin {
	hydra := mcpHydra("mcp:read")
	hydra.consentClientID, hydra.consentSubject = "client-1", "user-1"
	return hydra
}

func TestConsentHandler_recordsTheClientAsTheUsers(t *testing.T) {
	claimer, hydra := &fakeClaimer{}, claimHydra()

	rec := claimDecision(t, claimer, hydra, "read")

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	if !reflect.DeepEqual(claimer.claimed, []string{"client-1 user-1"}) || claimer.limit != hydralogin.MaxMCPClientsPerUser {
		t.Errorf("claimed = %v limit %d", claimer.claimed, claimer.limit)
	}
}

func TestConsentHandler_denyRecordsNothing(t *testing.T) {
	claimer := &fakeClaimer{}

	claimDecision(t, claimer, claimHydra(), "deny")

	if len(claimer.claimed) != 0 {
		t.Errorf("claimed = %v, want none", claimer.claimed)
	}
}

func TestConsentHandler_refusesWhenTheClientCannotBeRecorded(t *testing.T) {
	cases := map[string]struct {
		err     error
		subject string
		status  int
		say     string
	}{
		"too many clients":  {repo.ErrMCPClientLimit, "user-1", http.StatusForbidden, "minerva iam mcp-clients delete"},
		"another user's":    {repo.ErrMCPClientOwned, "user-1", http.StatusForbidden, "another user"},
		"never registered":  {repo.ErrNotFound, "user-1", http.StatusForbidden, "register"},
		"the store is down": {errors.New("db down"), "user-1", http.StatusInternalServerError, ""},
		"no signed-in user": {nil, "", http.StatusForbidden, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			hydra := claimHydra()
			hydra.consentSubject = tc.subject

			rec := claimDecision(t, &fakeClaimer{err: fmt.Errorf("wrapped: %w", tc.err)}, hydra, "write")

			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.status, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), tc.say) {
				t.Errorf("body %q lacks %q", rec.Body, tc.say)
			}
			if hydra.gotConsentAcceptChallenge != "" {
				t.Error("consent was accepted")
			}
		})
	}
}
