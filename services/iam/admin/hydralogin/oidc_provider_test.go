package hydralogin_test

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

// mockOIDC is an in-process OIDC issuer: discovery, JWKS and a token endpoint
// that returns whatever id_token claims the test configured.
type mockOIDC struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	claims func(issuer string) jwt.MapClaims

	gotTokenForm url.Values
	gotBasic     bool
	basicOnly    bool
}

func newMockOIDC(t *testing.T) *mockOIDC {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockOIDC{key: key}
	mux := http.NewServeMux()
	m.srv = httptest.NewServer(mux)
	t.Cleanup(m.srv.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		doc := map[string]any{
			"issuer": m.srv.URL, "authorization_endpoint": m.srv.URL + "/authorize",
			"token_endpoint": m.srv.URL + "/token", "jwks_uri": m.srv.URL + "/jwks",
		}
		if m.basicOnly {
			doc["token_endpoint_auth_methods_supported"] = []string{"client_secret_basic"}
		}
		_ = json.NewEncoder(w).Encode(doc)
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		m.gotTokenForm = r.PostForm
		_, _, m.gotBasic = r.BasicAuth()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, m.claims(m.srv.URL))
		tok.Header["kid"] = "k1"
		signed, _ := tok.SignedString(m.key)
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signed})
	})
	return m
}

func (m *mockOIDC) provider(t *testing.T) *hydralogin.OIDCProvider {
	t.Helper()
	p, err := hydralogin.NewOIDCProvider(hydralogin.OIDCConfig{
		Issuer: m.srv.URL, ClientID: "cid", ClientSecret: "csecret",
		RedirectURL: "https://iam.example.com/iam/login/callback", AllowInsecure: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func validClaims(nonce string) func(string) jwt.MapClaims {
	return func(iss string) jwt.MapClaims {
		return jwt.MapClaims{
			"iss": iss, "aud": "cid", "sub": "user-1", "email": "a@example.com", "email_verified": true,
			"nonce": nonce, "exp": time.Now().Add(time.Hour).Unix(),
		}
	}
}

func TestOIDCProvider_AuthCodeURLCarriesPKCEStateNonceAndScopes(t *testing.T) {
	m := newMockOIDC(t)
	p := m.provider(t)

	raw, err := p.AuthCodeURL(t.Context(), hydralogin.AuthRequest{State: "st", Nonce: "no", CodeChallenge: "ch"})

	if err != nil {
		t.Fatalf("AuthCodeURL: %v", err)
	}
	u, _ := url.Parse(raw)
	q := u.Query()
	if u.Path != "/authorize" || q.Get("client_id") != "cid" || q.Get("state") != "st" || q.Get("nonce") != "no" ||
		q.Get("code_challenge") != "ch" || q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" ||
		q.Get("scope") != "openid email" {
		t.Fatalf("unexpected URL: %s", raw)
	}
}

func TestOIDCProvider_ExchangeReturnsVerifiedIdentity(t *testing.T) {
	m := newMockOIDC(t)
	m.claims = validClaims("no")

	id, err := m.provider(t).Exchange(t.Context(), "code-1", hydralogin.ExchangeParams{Nonce: "no", CodeVerifier: "ver"})

	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if id.Subject != "user-1" || id.Email != "a@example.com" || !id.EmailVerified {
		t.Fatalf("identity: %+v", id)
	}
	if m.gotTokenForm.Get("code_verifier") != "ver" || m.gotTokenForm.Get("code") != "code-1" || m.gotTokenForm.Get("client_secret") != "csecret" {
		t.Fatalf("token form: %v", m.gotTokenForm)
	}
}

func TestOIDCProvider_ExchangeUsesBasicAuthWhenOnlyBasicAdvertised(t *testing.T) {
	m := newMockOIDC(t)
	m.basicOnly = true
	m.claims = validClaims("no")

	if _, err := m.provider(t).Exchange(t.Context(), "c", hydralogin.ExchangeParams{Nonce: "no", CodeVerifier: "v"}); err != nil {
		t.Fatal(err)
	}

	if !m.gotBasic || m.gotTokenForm.Get("client_secret") != "" {
		t.Fatalf("want basic auth without client_secret in the body: basic=%v form=%v", m.gotBasic, m.gotTokenForm)
	}
}

func TestOIDCProvider_ExchangeRejectsInvalidIDTokens(t *testing.T) {
	mutate := func(f func(c jwt.MapClaims)) func(string) jwt.MapClaims {
		return func(iss string) jwt.MapClaims { c := validClaims("no")(iss); f(c); return c }
	}
	cases := map[string]func(string) jwt.MapClaims{
		"wrong issuer":   mutate(func(c jwt.MapClaims) { c["iss"] = "https://evil.example.com" }),
		"wrong audience": mutate(func(c jwt.MapClaims) { c["aud"] = "someone-else" }),
		"expired":        mutate(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() }),
		"no exp":         mutate(func(c jwt.MapClaims) { delete(c, "exp") }),
		"nonce mismatch": mutate(func(c jwt.MapClaims) { c["nonce"] = "replayed" }),
		"missing nonce":  mutate(func(c jwt.MapClaims) { delete(c, "nonce") }),
		"missing sub":    mutate(func(c jwt.MapClaims) { delete(c, "sub") }),
	}
	for name, claims := range cases {
		t.Run(name, func(t *testing.T) {
			m := newMockOIDC(t)
			m.claims = claims

			_, err := m.provider(t).Exchange(t.Context(), "c", hydralogin.ExchangeParams{Nonce: "no", CodeVerifier: "v"})

			if err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestOIDCProvider_ExchangeRejectsTokenSignedByOtherKey(t *testing.T) {
	m := newMockOIDC(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	m.claims = validClaims("no")
	p := m.provider(t)
	m.key = other // /token now signs with a key the JWKS does not publish

	_, err := p.Exchange(t.Context(), "c", hydralogin.ExchangeParams{Nonce: "no", CodeVerifier: "v"})

	if err == nil {
		t.Fatal("want signature verification error")
	}
}

func TestOIDCProvider_EmailVerifiedFalseOrStringTrue(t *testing.T) {
	for name, tc := range map[string]struct {
		val  any
		want bool
	}{"false": {false, false}, "string true": {"true", true}, "absent": {nil, false}} {
		t.Run(name, func(t *testing.T) {
			m := newMockOIDC(t)
			m.claims = func(iss string) jwt.MapClaims {
				c := validClaims("no")(iss)
				if tc.val == nil {
					delete(c, "email_verified")
				} else {
					c["email_verified"] = tc.val
				}
				return c
			}

			id, err := m.provider(t).Exchange(t.Context(), "c", hydralogin.ExchangeParams{Nonce: "no", CodeVerifier: "v"})

			if err != nil || id.EmailVerified != tc.want {
				t.Fatalf("got %+v, %v; want verified=%v", id, err, tc.want)
			}
		})
	}
}

func TestNewOIDCProvider_RejectsInsecureIssuerAndMissingFields(t *testing.T) {
	base := hydralogin.OIDCConfig{Issuer: "https://sso.example.com", ClientID: "c", ClientSecret: "s", RedirectURL: "https://x/cb"}
	if _, err := hydralogin.NewOIDCProvider(base); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	for name, mod := range map[string]func(c *hydralogin.OIDCConfig){
		"http issuer":  func(c *hydralogin.OIDCConfig) { c.Issuer = "http://sso.example.com" },
		"no issuer":    func(c *hydralogin.OIDCConfig) { c.Issuer = "" },
		"creds in url": func(c *hydralogin.OIDCConfig) { c.Issuer = "https://u:p@sso.example.com" },
		"no client id": func(c *hydralogin.OIDCConfig) { c.ClientID = "" },
		"no secret":    func(c *hydralogin.OIDCConfig) { c.ClientSecret = "" },
		"no redirect":  func(c *hydralogin.OIDCConfig) { c.RedirectURL = "" },
	} {
		c := base
		mod(&c)
		if _, err := hydralogin.NewOIDCProvider(c); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestOIDCProvider_DiscoveryIssuerMismatchIsRejected(t *testing.T) {
	m := newMockOIDC(t)
	m.claims = validClaims("no")
	// Serve a discovery document that names a different issuer.
	liar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": "https://other.example.com",
			"authorization_endpoint": m.srv.URL + "/a", "token_endpoint": m.srv.URL + "/t", "jwks_uri": m.srv.URL + "/jwks"})
	}))
	defer liar.Close()
	p, _ := hydralogin.NewOIDCProvider(hydralogin.OIDCConfig{Issuer: liar.URL, ClientID: "cid", ClientSecret: "s", RedirectURL: "https://x/cb", AllowInsecure: true})

	if _, err := p.AuthCodeURL(t.Context(), hydralogin.AuthRequest{}); err == nil {
		t.Fatal("want issuer mismatch error")
	}
}
