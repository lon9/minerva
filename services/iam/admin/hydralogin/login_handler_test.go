package hydralogin_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeHydraAdmin struct {
	err          error
	skip         bool
	subject      string
	gotChallenge string

	acceptRedirectTo string
	acceptErr        error
	gotAcceptSubject string

	consentScope              []string
	consentAudience           []string
	consentErr                error
	gotConsentChallenge       string
	consentAcceptRedirectTo   string
	consentClientName         string
	consentClientID           string
	consentSubject            string
	consentDeviceFlow         bool
	consentRedirectURIs       []string
	consentClientAudience     []string
	consentRejectRedirectTo   string
	gotRejectChallenge        string
	consentAcceptErr          error
	gotConsentAcceptChallenge string
	gotGrantedScope           []string
	gotGrantedAudience        []string

	logoutErr                error
	gotLogoutChallenge       string
	logoutAcceptRedirectTo   string
	logoutAcceptErr          error
	gotLogoutAcceptChallenge string
}

func (f *fakeHydraAdmin) GetLoginRequest(ctx context.Context, challenge string) (bool, string, error) {
	f.gotChallenge = challenge
	return f.skip, f.subject, f.err
}

func (f *fakeHydraAdmin) AcceptLoginRequest(ctx context.Context, challenge, subject string) (string, error) {
	f.gotChallenge = challenge
	f.gotAcceptSubject = subject
	return f.acceptRedirectTo, f.acceptErr
}

func (f *fakeHydraAdmin) GetConsentRequest(ctx context.Context, challenge string) (hydralogin.ConsentRequest, error) {
	f.gotConsentChallenge = challenge
	return hydralogin.ConsentRequest{
		RequestedScope: f.consentScope, RequestedAudience: f.consentAudience,
		ClientID: f.consentClientID, Subject: f.consentSubject, RedirectURIs: f.consentRedirectURIs, ClientName: f.consentClientName, ClientAudience: f.consentClientAudience, DeviceFlow: f.consentDeviceFlow,
	}, f.consentErr
}

func (f *fakeHydraAdmin) RejectConsentRequest(_ context.Context, challenge string) (string, error) {
	f.gotRejectChallenge = challenge
	return f.consentRejectRedirectTo, nil
}

func (f *fakeHydraAdmin) AcceptConsentRequest(ctx context.Context, challenge string, grantedScope, grantedAudience []string) (string, error) {
	f.gotConsentAcceptChallenge = challenge
	f.gotGrantedScope = grantedScope
	f.gotGrantedAudience = grantedAudience
	return f.consentAcceptRedirectTo, f.consentAcceptErr
}

func (f *fakeHydraAdmin) GetLogoutRequest(ctx context.Context, challenge string) error {
	f.gotLogoutChallenge = challenge
	return f.logoutErr
}

func (f *fakeHydraAdmin) AcceptLogoutRequest(ctx context.Context, challenge string) (string, error) {
	f.gotLogoutAcceptChallenge = challenge
	return f.logoutAcceptRedirectTo, f.logoutAcceptErr
}

func newLoginHandler(hydra hydralogin.HydraAdmin, reg hydralogin.ProviderRegistry) *hydralogin.LoginHandler {
	return &hydralogin.LoginHandler{Hydra: hydra, Providers: reg, State: testStateCodec}
}

func serveLogin(h http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestLoginHandler_ServeHTTP_missingLoginChallengeReturns400(t *testing.T) {
	hydra := &fakeHydraAdmin{}
	h := newLoginHandler(hydra, oneProvider(&fakeProvider{}))

	rec := serveLogin(h, "/iam/login")

	assertStatus(t, rec, http.StatusBadRequest)
	if hydra.gotChallenge != "" {
		t.Fatalf("Hydra.GetLoginRequest called with %q, want no call", hydra.gotChallenge)
	}
}

func TestLoginHandler_ServeHTTP_invalidLoginChallengeReturns400(t *testing.T) {
	hydra := &fakeHydraAdmin{err: errors.New("challenge not found")}
	provider := &fakeProvider{url: "https://idp.example/auth"}
	h := newLoginHandler(hydra, oneProvider(provider))

	rec := serveLogin(h, "/iam/login?login_challenge=bad-challenge")

	assertStatus(t, rec, http.StatusBadRequest)
	if provider.gotAuthReq.State != "" {
		t.Fatalf("AuthCodeURL called with state %q, want no call", provider.gotAuthReq.State)
	}
}

func TestLoginHandler_ServeHTTP_singleProviderRedirectsWithFreshStateNonceAndPKCE(t *testing.T) {
	hydra := &fakeHydraAdmin{}
	const idpURL = "https://idp.example/auth?client_id=abc"
	provider := &fakeProvider{url: idpURL}
	h := newLoginHandler(hydra, oneProvider(provider))

	rec := serveLogin(h, "/iam/login?login_challenge=login-challenge-123")

	assertStatus(t, rec, http.StatusFound)
	if got := rec.Header().Get("Location"); got != idpURL {
		t.Fatalf("Location = %q, want %q", got, idpURL)
	}
	req := provider.gotAuthReq
	if req.State == "" || req.Nonce == "" || req.CodeChallenge == "" {
		t.Fatalf("auth request %+v must carry state, nonce and PKCE challenge", req)
	}
	if req.State == "login-challenge-123" {
		t.Fatal("state must be random, not the login_challenge")
	}
	// The cookie must let the callback resume exactly this login.
	cb := httptest.NewRequest(http.MethodGet, "/iam/login/callback", nil)
	for _, c := range rec.Result().Cookies() {
		cb.AddCookie(c)
	}
	st, err := testStateCodec.Open(cb, req.State)
	if err != nil || st.LoginChallenge != "login-challenge-123" || st.ProviderID != testProviderID || st.Nonce != req.Nonce {
		t.Fatalf("cookie state = %+v, %v", st, err)
	}
}

func TestLoginHandler_ServeHTTP_explicitProviderIsUsed(t *testing.T) {
	gh := &fakeProvider{url: "https://github.example/authorize"}
	reg := &fakeRegistry{
		providers: map[string]hydralogin.Provider{"github": gh, "google": &fakeProvider{url: "https://google.example/a"}},
		infos:     []hydralogin.ProviderInfo{{ID: "github"}, {ID: "google"}},
	}

	rec := serveLogin(newLoginHandler(&fakeHydraAdmin{}, reg), "/iam/login?login_challenge=c1&provider=github")

	assertStatus(t, rec, http.StatusFound)
	if got := rec.Header().Get("Location"); got != "https://github.example/authorize" {
		t.Fatalf("Location = %q", got)
	}
}

func TestLoginHandler_ServeHTTP_unknownOrDisabledProviderReturns400(t *testing.T) {
	h := newLoginHandler(&fakeHydraAdmin{}, oneProvider(&fakeProvider{}))

	rec := serveLogin(h, "/iam/login?login_challenge=c1&provider=nope")

	assertStatus(t, rec, http.StatusBadRequest)
}

func TestLoginHandler_ServeHTTP_multipleProvidersWithoutChoiceRendersEscapedChooser(t *testing.T) {
	reg := &fakeRegistry{infos: []hydralogin.ProviderInfo{
		{ID: "github", DisplayName: "GitHub"},
		{ID: "corp", DisplayName: `<script>alert(1)</script>`},
	}}

	rec := serveLogin(newLoginHandler(&fakeHydraAdmin{}, reg), "/iam/login?login_challenge=c%261")

	assertStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if !strings.Contains(body, "GitHub") || !strings.Contains(body, "provider=github") {
		t.Fatalf("chooser must list providers: %s", body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatalf("display name must be HTML-escaped: %s", body)
	}
	if !strings.Contains(body, "login_challenge=c%261") {
		t.Fatalf("login_challenge must be URL-encoded into each link: %s", body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("chooser must not be cached")
	}
}

func TestLoginHandler_ServeHTTP_noEnabledProviderReturns503(t *testing.T) {
	rec := serveLogin(newLoginHandler(&fakeHydraAdmin{}, &fakeRegistry{}), "/iam/login?login_challenge=c1")

	assertStatus(t, rec, http.StatusServiceUnavailable)
}

func TestLoginHandler_ServeHTTP_providerUnavailableReturns502(t *testing.T) {
	provider := &fakeProvider{authErr: errors.New("discovery failed")}

	rec := serveLogin(newLoginHandler(&fakeHydraAdmin{}, oneProvider(provider)), "/iam/login?login_challenge=c1")

	assertStatus(t, rec, http.StatusBadGateway)
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("no state cookie may be set when the redirect cannot be built")
	}
}

func TestLoginHandler_ServeHTTP_skipTrueAcceptsLoginWithoutRedirectingToProvider(t *testing.T) {
	hydra := &fakeHydraAdmin{skip: true, subject: "user-123", acceptRedirectTo: "https://hydra.example/oauth2/auth?resume=1"}
	provider := &fakeProvider{url: "https://idp.example/auth"}

	rec := serveLogin(newLoginHandler(hydra, oneProvider(provider)), "/iam/login?login_challenge=login-challenge-123")

	assertStatus(t, rec, http.StatusFound)
	if hydra.gotAcceptSubject != "user-123" {
		t.Fatalf("Hydra.AcceptLoginRequest subject = %q, want %q", hydra.gotAcceptSubject, "user-123")
	}
	if got := rec.Header().Get("Location"); got != hydra.acceptRedirectTo {
		t.Fatalf("Location = %q, want %q", got, hydra.acceptRedirectTo)
	}
	if provider.gotAuthReq.State != "" {
		t.Fatal("provider must not be contacted when Hydra already has a session")
	}
}

func TestLoginHandler_ServeHTTP_skipTrueAcceptLoginRequestFailureReturns502(t *testing.T) {
	hydra := &fakeHydraAdmin{skip: true, subject: "user-123", acceptErr: errors.New("hydra unavailable")}

	rec := serveLogin(newLoginHandler(hydra, oneProvider(&fakeProvider{})), "/iam/login?login_challenge=login-challenge-123")

	assertStatus(t, rec, http.StatusBadGateway)
}

func TestProvidersHandler_ListsEnabledProvidersWithoutSecrets(t *testing.T) {
	reg := &fakeRegistry{infos: []hydralogin.ProviderInfo{{ID: "github", Type: "github", DisplayName: "GitHub"}}}
	rec := httptest.NewRecorder()

	(&hydralogin.ProvidersHandler{Providers: reg}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/iam/login/providers", nil))

	assertStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"providers":[{"id":"github","type":"github","display_name":"GitHub"}]}` {
		t.Fatalf("body = %s", got)
	}
}

func TestProvidersHandler_RegistryFailureReturns502(t *testing.T) {
	rec := httptest.NewRecorder()

	(&hydralogin.ProvidersHandler{Providers: &fakeRegistry{err: errors.New("db")}}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	assertStatus(t, rec, http.StatusBadGateway)
}
