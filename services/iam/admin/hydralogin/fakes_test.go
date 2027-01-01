package hydralogin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// testProviderID is the provider id the callback tests log in through.
const testProviderID = "google"

// fakeProvider is a hydralogin.Provider that returns canned results.
type fakeProvider struct {
	url string

	gotAuthReq hydralogin.AuthRequest
	authErr    error

	identity    hydralogin.Identity
	exchangeErr error
	gotCode     string
	gotParams   hydralogin.ExchangeParams
}

func (f *fakeProvider) AuthCodeURL(_ context.Context, req hydralogin.AuthRequest) (string, error) {
	f.gotAuthReq = req
	return f.url, f.authErr
}

func (f *fakeProvider) Exchange(_ context.Context, code string, v hydralogin.ExchangeParams) (hydralogin.Identity, error) {
	f.gotCode = code
	f.gotParams = v
	return f.identity, f.exchangeErr
}

// fakeRegistry is a hydralogin.ProviderRegistry over a fixed set.
type fakeRegistry struct {
	providers map[string]hydralogin.Provider
	infos     []hydralogin.ProviderInfo
	err       error
}

func (f *fakeRegistry) Provider(_ context.Context, id string) (hydralogin.Provider, error) {
	if f.err != nil {
		return nil, f.err
	}
	p, ok := f.providers[id]
	if !ok {
		return nil, hydralogin.ErrProviderNotFound
	}
	return p, nil
}

func (f *fakeRegistry) Enabled(context.Context) ([]hydralogin.ProviderInfo, error) {
	return f.infos, f.err
}

// oneProvider registers p under testProviderID as the only enabled provider.
func oneProvider(p hydralogin.Provider) *fakeRegistry {
	return &fakeRegistry{
		providers: map[string]hydralogin.Provider{testProviderID: p},
		infos:     []hydralogin.ProviderInfo{{ID: testProviderID, Type: "oidc", DisplayName: "Google"}},
	}
}

var testStateCodec = func() hydralogin.LoginStateCodec {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	kr, err := newTestKeyring(key)
	if err != nil {
		panic(err)
	}
	return hydralogin.LoginStateCodec{Keys: kr}
}()

// callbackRequest builds the IdP's redirect back to the callback, carrying a
// valid login-state cookie for Hydra login challenge "login-challenge-123".
func callbackRequest(code string) *http.Request {
	st, _, err := testStateCodec.NewLoginState("login-challenge-123", testProviderID)
	if err != nil {
		panic(err)
	}
	rec := httptest.NewRecorder()
	if err := testStateCodec.SetCookie(rec, st); err != nil {
		panic(err)
	}
	target := "/iam/login/callback?state=" + st.State
	if code != "" {
		target += "&code=" + code
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	return req
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("status = %d, want %d", rec.Code, want)
	}
}
