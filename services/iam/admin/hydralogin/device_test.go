package hydralogin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/lon9/minerva/db/repo"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

type fakeDeviceAccepter struct {
	redirectTo   string
	err          error
	gotChallenge string
	gotUserCode  string
	calls        int
}

func (f *fakeDeviceAccepter) AcceptDeviceUserCode(_ context.Context, challenge, userCode string) (string, error) {
	f.calls++
	f.gotChallenge, f.gotUserCode = challenge, userCode
	return f.redirectTo, f.err
}

type fakeAccounts struct{ err error }

func (f fakeAccounts) GetByID(_ context.Context, id string) (repo.User, error) {
	return repo.User{ID: id, Email: "alice@example.com"}, f.err
}

const verifyPath = "/iam/device/verify?device_challenge=d-1"

var hiddenPattern = regexp.MustCompile(`name="(\w+)" value="([^"]*)"`)

func hiddenFields(body string) map[string]string {
	fields := map[string]string{}
	for _, m := range hiddenPattern.FindAllStringSubmatch(body, -1) {
		fields[m[1]] = m[2]
	}
	return fields
}

func postForm(target string, form url.Values, cookies []*http.Cookie) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return req
}

// enterCode loads the entry page and submits userCode from the same browser.
func enterCode(t *testing.T, accepter *fakeDeviceAccepter, userCode string) *httptest.ResponseRecorder {
	t.Helper()
	h := &hydralogin.DeviceVerifyHandler{Hydra: accepter}
	page := httptest.NewRecorder()
	h.ServeHTTP(page, httptest.NewRequest(http.MethodGet, verifyPath, nil))
	fields := hiddenFields(page.Body.String())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, postForm("/iam/device/verify", url.Values{
		"device_challenge": {fields["device_challenge"]},
		"csrf_token":       {fields["csrf_token"]},
		"user_code":        {userCode},
	}, page.Result().Cookies()))
	return rec
}

func TestDeviceVerifyHandler_getNeverAcceptsAPrefilledCode(t *testing.T) {
	accepter := &fakeDeviceAccepter{}
	rec := httptest.NewRecorder()

	(&hydralogin.DeviceVerifyHandler{Hydra: accepter}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, verifyPath+"&user_code=BCDFGHJK", nil))

	assertStatus(t, rec, http.StatusOK)
	if accepter.calls != 0 {
		t.Fatal("GET accepted the user code")
	}
	if !strings.Contains(rec.Body.String(), `value="BCDFGHJK"`) {
		t.Error("the code is not prefilled")
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q, want the page unframeable", csp)
	}
}

func TestDeviceVerifyHandler_acceptsTheTypedCodeAndRemembersItForTheConfirmation(t *testing.T) {
	accepter := &fakeDeviceAccepter{redirectTo: "https://hydra.example/oauth2/device/verify?device_verifier=v"}

	rec := enterCode(t, accepter, " bcdf-ghjk ")

	assertStatus(t, rec, http.StatusSeeOther)
	if rec.Header().Get("Location") != accepter.redirectTo {
		t.Errorf("Location = %q", rec.Header().Get("Location"))
	}
	if accepter.gotUserCode != "BCDFGHJK" || accepter.gotChallenge != "d-1" {
		t.Errorf("accepted (%q, %q)", accepter.gotChallenge, accepter.gotUserCode)
	}
	var remembered bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == hydralogin.DeviceCodeCookieName {
			remembered = c.Value == "BCDFGHJK" && c.HttpOnly && c.SameSite == http.SameSiteLaxMode
		}
	}
	if !remembered {
		t.Error("the code was not bound to the browser")
	}
}

func TestDeviceVerifyHandler_refusesAFormWithoutItsCSRFCookie(t *testing.T) {
	accepter := &fakeDeviceAccepter{}
	rec := httptest.NewRecorder()

	(&hydralogin.DeviceVerifyHandler{Hydra: accepter}).ServeHTTP(rec, postForm("/iam/device/verify", url.Values{
		"device_challenge": {"d-1"}, "csrf_token": {"guessed"}, "user_code": {"BCDFGHJK"},
	}, nil))

	assertStatus(t, rec, http.StatusForbidden)
	if accepter.calls != 0 {
		t.Fatal("the code was accepted")
	}
}

func TestDeviceVerifyHandler_asksAgainForAnUnknownCode(t *testing.T) {
	accepter := &fakeDeviceAccepter{err: hydralogin.ErrDeviceCodeRejected}

	rec := enterCode(t, accepter, "ZZZZZZZZ")

	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "invalid or expired") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func deviceHydra(audience string, clientID string) *fakeHydraAdmin {
	return &fakeHydraAdmin{
		consentScope:            []string{"openid", "offline_access"},
		consentClientID:         clientID,
		consentSubject:          "user-1",
		consentClientAudience:   []string{audience},
		consentClientName:       "minerva <CLI>",
		consentDeviceFlow:       true,
		consentAcceptRedirectTo: "https://hydra.example/oauth2/device/verify?consent_verifier=1",
		consentRejectRedirectTo: "https://hydra.example/oauth2/device/verify?consent_verifier=2",
	}
}

func deviceConsent(hydra *fakeHydraAdmin) *hydralogin.ConsentHandler {
	return &hydralogin.ConsentHandler{
		Hydra: hydra, FirstPartyClients: []string{"minerva-cli"},
		MCPClients: &fakeClaimer{}, Accounts: fakeAccounts{},
	}
}

var enteredCode = &http.Cookie{Name: hydralogin.DeviceCodeCookieName, Value: "BCDFGHJK"}

func showConfirmation(t *testing.T, h *hydralogin.ConsentHandler, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, consentURL, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestConsentHandler_neverGrantsADeviceFlowWithoutAsking(t *testing.T) {
	for _, tc := range []struct{ name, audience, clientID string }{
		{"the CLI", "minerva-gateway", "minerva-cli"},
		{"an MCP client", "minerva-mcp", "client-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hydra := deviceHydra(tc.audience, tc.clientID)

			rec := showConfirmation(t, deviceConsent(hydra), enteredCode)

			assertStatus(t, rec, http.StatusOK)
			if hydra.gotConsentAcceptChallenge != "" {
				t.Fatal("consent was accepted without asking")
			}
			body := rec.Body.String()
			for _, want := range []string{"alice@example.com", "minerva &lt;CLI&gt;", "BCDFGHJK", `value="deny"`, `name="confirm_token"`} {
				if !strings.Contains(body, want) {
					t.Errorf("page lacks %q", want)
				}
			}
		})
	}
}

func TestConsentHandler_refusesADeviceFlowFromABrowserThatDidNotEnterTheCode(t *testing.T) {
	hydra := deviceHydra("minerva-gateway", "minerva-cli")

	rec := showConfirmation(t, deviceConsent(hydra))

	assertStatus(t, rec, http.StatusForbidden)
	if hydra.gotConsentAcceptChallenge != "" {
		t.Fatal("consent was accepted")
	}
}

func TestConsentHandler_grantsADeviceFlowOnlyWithBothConfirmationProofs(t *testing.T) {
	hydra := deviceHydra("minerva-gateway", "minerva-cli")
	h := deviceConsent(hydra)
	page := showConfirmation(t, h, enteredCode)
	token := hiddenFields(page.Body.String())["confirm_token"]
	cookies := append(page.Result().Cookies(), enteredCode)
	form := func(token string) url.Values {
		return url.Values{"consent_challenge": {"c-1"}, "access": {"allow"}, "confirm_token": {token}}
	}

	for name, req := range map[string]*http.Request{
		"no cookie":   postForm("/iam/consent", form(token), []*http.Cookie{enteredCode}),
		"no field":    postForm("/iam/consent", form(""), cookies),
		"wrong field": postForm("/iam/consent", form("other"), cookies),
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || hydra.gotConsentAcceptChallenge != "" {
			t.Fatalf("%s: status = %d, accepted %q", name, rec.Code, hydra.gotConsentAcceptChallenge)
		}
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, postForm("/iam/consent", form(token), cookies))

	assertStatus(t, rec, http.StatusSeeOther)
	cleared := map[string]bool{}
	for _, c := range rec.Result().Cookies() {
		cleared[c.Name] = c.MaxAge < 0
	}
	if !cleared[hydralogin.DeviceCodeCookieName] {
		t.Error("the typed code outlives the decision")
	}
	if rec.Header().Get("Location") != hydra.consentAcceptRedirectTo {
		t.Errorf("Location = %q", rec.Header().Get("Location"))
	}
	if strings.Join(hydra.gotGrantedAudience, " ") != "minerva-gateway" {
		t.Errorf("audience = %v", hydra.gotGrantedAudience)
	}
}

func TestConsentHandler_denyingADeviceFlowRejectsItAndStaysOnThePage(t *testing.T) {
	hydra := deviceHydra("minerva-gateway", "minerva-cli")
	h := deviceConsent(hydra)
	page := showConfirmation(t, h, enteredCode)
	token := hiddenFields(page.Body.String())["confirm_token"]

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, postForm("/iam/consent", url.Values{
		"consent_challenge": {"c-1"}, "access": {"deny"}, "confirm_token": {token},
	}, append(page.Result().Cookies(), enteredCode)))

	assertStatus(t, rec, http.StatusOK)
	if hydra.gotConsentAcceptChallenge != "" || hydra.gotRejectChallenge != "c-1" {
		t.Errorf("accepted %q, rejected %q", hydra.gotConsentAcceptChallenge, hydra.gotRejectChallenge)
	}
}

func TestDeviceDoneHandler_sendsTheUserBackToTheTerminal(t *testing.T) {
	rec := httptest.NewRecorder()

	(&hydralogin.DeviceDoneHandler{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/iam/device/done", nil))

	assertStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), "close this window") {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestDeviceConfigHandler_publishesHydrasOwnEndpoints(t *testing.T) {
	rec := httptest.NewRecorder()

	(&hydralogin.DeviceConfigHandler{ClientID: "minerva-cli", HydraPublicURL: "https://hydra.example/", Endpoint: "gw:443"}).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/iam/device/config", nil))

	var got map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"client_id":                     "minerva-cli",
		"device_authorization_endpoint": "https://hydra.example/oauth2/device/auth",
		"token_endpoint":                "https://hydra.example/oauth2/token",
		"endpoint":                      "gw:443",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if len(got) != len(want) {
		t.Errorf("got %v", got)
	}
}

func TestHydraClient_AcceptDeviceUserCode(t *testing.T) {
	status := http.StatusOK
	var gotChallenge, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/admin/oauth2/auth/requests/device/accept" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		gotChallenge = r.URL.Query().Get("device_challenge")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"redirect_to":"https://hydra.example/next"}`))
	}))
	defer srv.Close()
	c := &hydralogin.HydraClient{AdminURL: srv.URL}

	got, err := c.AcceptDeviceUserCode(context.Background(), "d-1", "BCDFGHJK")

	if err != nil || got != "https://hydra.example/next" || gotChallenge != "d-1" || gotBody != `{"user_code":"BCDFGHJK"}` {
		t.Fatalf("got %q, %v (challenge %q, body %q)", got, err, gotChallenge, gotBody)
	}
	status = http.StatusBadRequest
	if _, err := c.AcceptDeviceUserCode(context.Background(), "d-1", "BCDFGHJK"); !errors.Is(err, hydralogin.ErrDeviceCodeRejected) {
		t.Errorf("400: err = %v", err)
	}
	status = http.StatusInternalServerError
	if _, err := c.AcceptDeviceUserCode(context.Background(), "d-1", "BCDFGHJK"); err == nil || errors.Is(err, hydralogin.ErrDeviceCodeRejected) {
		t.Errorf("500: err = %v", err)
	}
}

func TestHydraClient_GetConsentRequest_recognisesADeviceFlow(t *testing.T) {
	for requestURL, want := range map[string]bool{
		"https://hydra.example/oauth2/device/verify?client_id=c":                                    true,
		"https://hydra.example/oauth2/auth?client_id=c":                                             false,
		"https://hydra.example/oauth2/auth?redirect_uri=https%3A%2F%2Fx%2Foauth2%2Fdevice%2Fverify": false,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"request_url": requestURL, "client": map[string]any{"redirect_uris": []string{"http://127.0.0.1/cb"}}})
		}))
		got, err := (&hydralogin.HydraClient{AdminURL: srv.URL}).GetConsentRequest(context.Background(), "c-1")
		srv.Close()
		if err != nil || got.DeviceFlow != want {
			t.Errorf("%s: DeviceFlow = %v, %v", requestURL, got.DeviceFlow, err)
		}
		if want && len(got.RedirectURIs) != 0 {
			t.Errorf("a device flow returns to no redirect URI, got %v", got.RedirectURIs)
		}
	}
}
