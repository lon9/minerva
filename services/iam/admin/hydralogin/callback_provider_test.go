package hydralogin_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/pkg/auditlog"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// callbackRequestFor is callbackRequest for an arbitrary provider id.
func callbackRequestFor(t *testing.T, providerID, code string) (*http.Request, hydralogin.LoginState) {
	t.Helper()
	st, _, err := testStateCodec.NewLoginState("login-challenge-123", providerID)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := testStateCodec.SetCookie(rec, st); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/iam/login/callback?code="+code+"&state="+st.State, nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	return req, st
}

func TestCallbackHandler_ServeHTTP_usesProviderFromStateCookieAndPassesNonceAndVerifier(t *testing.T) {
	gh := &fakeProvider{identity: hydralogin.Identity{Subject: "4242", Email: "o@example.com", EmailVerified: true}}
	reg := &fakeRegistry{providers: map[string]hydralogin.Provider{"github": gh}}
	users := &fakeUserResolver{userID: "user-1"}
	h := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/"}, Providers: reg, State: testStateCodec, Users: users,
	}
	req, st := callbackRequestFor(t, "github", "gh-code")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	assertStatus(t, rec, http.StatusFound)
	if users.gotProvider != "github" || users.gotProviderSubject != "4242" {
		t.Fatalf("resolved (%q, %q), want (github, 4242)", users.gotProvider, users.gotProviderSubject)
	}
	if gh.gotParams.Nonce != st.Nonce || gh.gotParams.CodeVerifier != st.CodeVerifier || gh.gotCode != "gh-code" {
		t.Fatalf("exchange got code=%q params=%+v, want the cookie's nonce/verifier", gh.gotCode, gh.gotParams)
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "iam_login_state" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("the single-use state cookie must be cleared after the callback")
	}
}

func TestCallbackHandler_ServeHTTP_rejectsMissingForgedOrMismatchedStateWithoutCallingProvider(t *testing.T) {
	provider := &fakeProvider{identity: hydralogin.Identity{Subject: "s"}}
	h := &hydralogin.CallbackHandler{Hydra: &fakeHydraAdmin{}, Providers: oneProvider(provider), State: testStateCodec, Users: &fakeUserResolver{}}

	noCookie := httptest.NewRequest(http.MethodGet, "/iam/login/callback?code=c&state=whatever", nil)
	mismatch := callbackRequest("c")
	q := mismatch.URL.Query()
	q.Set("state", "attacker-chosen")
	mismatch.URL.RawQuery = q.Encode()
	forged := httptest.NewRequest(http.MethodGet, "/iam/login/callback?code=c&state=x", nil)
	forged.AddCookie(&http.Cookie{Name: "iam_login_state", Value: "k1.AAAA.BBBB"})

	for name, req := range map[string]*http.Request{"no cookie": noCookie, "state mismatch": mismatch, "forged cookie": forged} {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			assertStatus(t, rec, http.StatusBadRequest)
		})
	}
	if provider.gotCode != "" {
		t.Fatalf("provider.Exchange called with %q, want no call", provider.gotCode)
	}
}

func TestCallbackHandler_ServeHTTP_unknownProviderInCookieReturns502(t *testing.T) {
	h := &hydralogin.CallbackHandler{Hydra: &fakeHydraAdmin{}, Providers: &fakeRegistry{}, State: testStateCodec, Users: &fakeUserResolver{}}
	req, _ := callbackRequestFor(t, "removed-idp", "c")
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, req)

	assertStatus(t, rec, http.StatusBadGateway)
}

func TestCallbackHandler_ServeHTTP_doesNotBootstrapOperatorFromUnverifiedEmail(t *testing.T) {
	provider := &fakeProvider{identity: hydralogin.Identity{Subject: "s", Email: "admin@example.com", EmailVerified: false}}
	ops := &fakeOperatorRegistrar{}
	h := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/"}, Providers: oneProvider(provider), State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1"}, Operators: ops, BootstrapOperatorEmail: "admin@example.com",
	}
	rec := httptest.NewRecorder()

	h.ServeHTTP(rec, callbackRequest("c"))

	assertStatus(t, rec, http.StatusFound)
	if ops.gotUserID != "" {
		t.Fatalf("Operators.Register called for %q; an unverified email must not bootstrap an Operator", ops.gotUserID)
	}
}

func TestCallbackHandler_audit_recordsTheProviderOfTheLoginAndOfItsFailure(t *testing.T) {
	rec := &recordingAudit{}
	okProvider := &fakeProvider{identity: hydralogin.Identity{Subject: "s", Email: "a@example.com", EmailVerified: true}}
	badProvider := &fakeProvider{exchangeErr: http.ErrAbortHandler}
	reg := &fakeRegistry{providers: map[string]hydralogin.Provider{"corp-sso": okProvider, "github": badProvider}}
	h := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://minerva.example/"}, Providers: reg, State: testStateCodec,
		Users: &fakeUserResolver{userID: "user-1"}, Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	okReq, _ := callbackRequestFor(t, "corp-sso", "c")
	h.ServeHTTP(httptest.NewRecorder(), okReq)
	badReq, _ := callbackRequestFor(t, "github", "c")
	h.ServeHTTP(httptest.NewRecorder(), badReq)

	events := rec.all()
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	if got := metadataOf(t, events[0])["provider"]; got != "corp-sso" || events[0].Outcome != auditlog.OutcomeSuccess {
		t.Fatalf("login event provider=%v outcome=%v", got, events[0].Outcome)
	}
	if got := metadataOf(t, events[1])["provider"]; got != "github" || events[1].Outcome != auditlog.OutcomeDenied {
		t.Fatalf("failure event provider=%v outcome=%v", got, events[1].Outcome)
	}
}

func TestCallbackHandler_audit_invalidStateIsRecordedUnderUnknownProvider(t *testing.T) {
	rec := &recordingAudit{}
	h := &hydralogin.CallbackHandler{
		Hydra: &fakeHydraAdmin{}, Providers: &fakeRegistry{}, State: testStateCodec, Users: &fakeUserResolver{},
		Audit: newLoginAudit(t, rec, hydralogin.LoginAuditOptions{}),
	}

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/iam/login/callback?code=c&state=s", nil))

	events := rec.all()
	if len(events) != 1 || metadataOf(t, events[0])["provider"] != "unknown" || metadataOf(t, events[0])["reason"] != "invalid_login_state" {
		t.Fatalf("events = %+v", events)
	}
}

func TestCallbackHandler_ServeHTTP_storesNoEmailWhenUnverified(t *testing.T) {
	provider := &fakeProvider{identity: hydralogin.Identity{Subject: "s", Email: "ceo@example.com", EmailVerified: false}}
	users := &fakeUserResolver{userID: "user-1"}
	h := &hydralogin.CallbackHandler{Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://m/"}, Providers: oneProvider(provider), State: testStateCodec, Users: users}

	h.ServeHTTP(httptest.NewRecorder(), callbackRequest("c"))

	if users.gotEmail != "" {
		t.Fatalf("stored email %q for an unverified identity", users.gotEmail)
	}
}

func TestCallbackHandler_ServeHTTP_bootstrapOperatorPinnedToProvider(t *testing.T) {
	for _, tc := range []struct {
		pin  string
		want bool
	}{{"corp", false}, {testProviderID, true}, {"", true}} {
		ops := &fakeOperatorRegistrar{}
		provider := &fakeProvider{identity: hydralogin.Identity{Subject: "s", Email: "admin@example.com", EmailVerified: true}}
		h := &hydralogin.CallbackHandler{
			Hydra: &fakeHydraAdmin{acceptRedirectTo: "https://m/"}, Providers: oneProvider(provider), State: testStateCodec,
			Users: &fakeUserResolver{userID: "u"}, Operators: ops, BootstrapOperatorEmail: "admin@example.com", BootstrapOperatorProvider: tc.pin,
		}

		h.ServeHTTP(httptest.NewRecorder(), callbackRequest("c"))

		if got := ops.gotUserID != ""; got != tc.want {
			t.Errorf("pin=%q: registered=%v, want %v", tc.pin, got, tc.want)
		}
	}
}
