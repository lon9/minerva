package hydralogin_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

func TestConsentHandler_ServeHTTP_missingConsentChallengeReturns400(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{}
	h := &hydralogin.ConsentHandler{Hydra: hydra, FirstPartyClients: []string{"web-console"}}
	req := httptest.NewRequest(http.MethodGet, "/iam/consent", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if hydra.gotConsentChallenge != "" {
		t.Fatalf("Hydra.GetConsentRequest called with %q, want no call", hydra.gotConsentChallenge)
	}
}

func TestConsentHandler_ServeHTTP_invalidConsentChallengeReturns400(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{consentErr: errors.New("challenge not found")}
	h := &hydralogin.ConsentHandler{Hydra: hydra, FirstPartyClients: []string{"web-console"}}
	req := httptest.NewRequest(http.MethodGet, "/iam/consent?consent_challenge=bad-challenge", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if hydra.gotConsentChallenge != "bad-challenge" {
		t.Fatalf("Hydra.GetConsentRequest challenge = %q, want %q", hydra.gotConsentChallenge, "bad-challenge")
	}
	if hydra.gotConsentAcceptChallenge != "" {
		t.Fatalf("Hydra.AcceptConsentRequest called with challenge %q, want no call", hydra.gotConsentAcceptChallenge)
	}
}

func TestConsentHandler_ServeHTTP_hydraAcceptFailureReturns502(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{
		consentClientID:  "web-console",
		consentScope:     []string{"openid", "offline"},
		consentAcceptErr: errors.New("hydra unreachable"),
	}
	h := &hydralogin.ConsentHandler{Hydra: hydra, FirstPartyClients: []string{"web-console"}}
	req := httptest.NewRequest(http.MethodGet, "/iam/consent?consent_challenge=consent-challenge-123", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if !reflect.DeepEqual(hydra.gotGrantedScope, []string{"openid", "offline"}) {
		t.Fatalf("Hydra.AcceptConsentRequest grantedScope = %v, want %v", hydra.gotGrantedScope, []string{"openid", "offline"})
	}
}

func TestConsentHandler_ServeHTTP_grantsGatewayAudienceEvenWhenClientRequestedNone(t *testing.T) {
	// Arrange: VS Code's/GitHub Copilot's built-in MCP OAuth client (and
	// generic OAuth 2.1 clients generally) doesn't know Hydra's proprietary
	// "audience" query param that Web Console sends explicitly
	// (web/packages/auth/src/login.ts) - it requests no audience at all, so
	// Hydra's own requested_access_token_audience comes back empty here.
	// Granting only what was requested would issue a token with no `aud`
	// claim, which pkg/tokenverify then rejects ("aud claim is required").
	// Since Phase 1 has only first-party clients on minerva's single fixed
	// audience design (ADR-0034 Alternative 3), the consent handler must
	// grant GatewayAudience unconditionally rather than mirror whatever the
	// client happened to request.
	hydra := &fakeHydraAdmin{
		consentClientID:         "web-console",
		consentScope:            []string{"openid", "offline"},
		consentAudience:         nil,
		consentAcceptRedirectTo: "https://minerva.example/oauth2/auth?resume=1",
	}
	h := &hydralogin.ConsentHandler{Hydra: hydra, FirstPartyClients: []string{"web-console"}}
	req := httptest.NewRequest(http.MethodGet, "/iam/consent?consent_challenge=consent-challenge-123", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if !reflect.DeepEqual(hydra.gotGrantedAudience, []string{hydralogin.GatewayAudience}) {
		t.Fatalf("Hydra.AcceptConsentRequest grantedAudience = %v, want %v", hydra.gotGrantedAudience, []string{hydralogin.GatewayAudience})
	}
}

func TestConsentHandler_ServeHTTP_successGrantsRequestedScopeAndRedirects(t *testing.T) {
	// Arrange
	hydra := &fakeHydraAdmin{
		consentClientID:         "web-console",
		consentScope:            []string{"openid", "offline"},
		consentAudience:         []string{"minerva-gateway"},
		consentAcceptRedirectTo: "https://minerva.example/oauth2/auth?resume=1",
	}
	h := &hydralogin.ConsentHandler{Hydra: hydra, FirstPartyClients: []string{"web-console"}}
	req := httptest.NewRequest(http.MethodGet, "/iam/consent?consent_challenge=consent-challenge-123", nil)
	rec := httptest.NewRecorder()

	// Act
	h.ServeHTTP(rec, req)

	// Assert
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got := rec.Header().Get("Location"); got != "https://minerva.example/oauth2/auth?resume=1" {
		t.Fatalf("Location = %q, want %q", got, "https://minerva.example/oauth2/auth?resume=1")
	}
	if hydra.gotConsentChallenge != "consent-challenge-123" {
		t.Fatalf("Hydra.GetConsentRequest challenge = %q, want %q", hydra.gotConsentChallenge, "consent-challenge-123")
	}
	if hydra.gotConsentAcceptChallenge != "consent-challenge-123" {
		t.Fatalf("Hydra.AcceptConsentRequest challenge = %q, want %q", hydra.gotConsentAcceptChallenge, "consent-challenge-123")
	}
	if !reflect.DeepEqual(hydra.gotGrantedScope, []string{"openid", "offline"}) {
		t.Fatalf("Hydra.AcceptConsentRequest grantedScope = %v, want %v", hydra.gotGrantedScope, []string{"openid", "offline"})
	}
	if !reflect.DeepEqual(hydra.gotGrantedAudience, []string{"minerva-gateway"}) {
		t.Fatalf("Hydra.AcceptConsentRequest grantedAudience = %v, want %v", hydra.gotGrantedAudience, []string{"minerva-gateway"})
	}
}

func TestConsentHandler_refusesAClientThatIsNeitherFirstPartyNorMCP(t *testing.T) {
	cases := map[string]struct {
		clientID   string
		firstParty []string
	}{
		"unknown client":                   {"someone-else", []string{"web-console"}},
		"no first-party clients":           {"web-console", nil},
		"empty id against an unset client": {"", []string{""}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			hydra := &fakeHydraAdmin{consentClientID: tc.clientID, consentScope: []string{"openid"}}
			h := &hydralogin.ConsentHandler{Hydra: hydra, FirstPartyClients: tc.firstParty}
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/iam/consent?consent_challenge=c-1", nil))

			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
			if hydra.gotConsentAcceptChallenge != "" {
				t.Fatal("consent was accepted")
			}
		})
	}
}
