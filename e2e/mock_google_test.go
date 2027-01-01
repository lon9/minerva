package e2e

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/lon9/minerva/pkg/secretbox"
	"github.com/lon9/minerva/services/iam/admin/hydralogin"
)

const mockGoogleKeyID = "mock-google-key-1"

// loginIdP is an external login identity provider mock the IAM Admin e2e
// harness can wire in as its only provider.
type loginIdP interface {
	loginWiring(t *testing.T, clientID, redirectURL string) (hydralogin.ProviderRegistry, hydralogin.LoginStateCodec)
}

// newLoginStateCodec builds a LoginStateCodec with a throwaway key.
func newLoginStateCodec(t *testing.T) hydralogin.LoginStateCodec {
	t.Helper()
	key := make([]byte, secretbox.KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	keys, err := secretbox.NewKeyring("e2e", map[string][]byte{"e2e": key})
	if err != nil {
		t.Fatal(err)
	}
	return hydralogin.LoginStateCodec{Keys: keys}
}

// mockGoogleServer stands in for an external OIDC identity provider (real
// Google credentials aren't available in this test environment). It is a
// working OIDC issuer for what hydralogin.OIDCProvider calls: discovery, the
// authorization endpoint (which immediately redirects back with a code, like
// an already-signed-in browser), the token endpoint (returns an id_token whose
// nonce is the one the authorization request carried) and the JWKS endpoint.
type mockGoogleServer struct {
	server  *httptest.Server
	key     *rsa.PrivateKey
	subject string
	email   string

	mu    sync.Mutex
	codes map[string]string // authorization code -> nonce
}

func newMockGoogleServer(t *testing.T, subject, email string) *mockGoogleServer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate mock google RSA key: %v", err)
	}
	m := &mockGoogleServer{key: key, subject: subject, email: email, codes: map[string]string{}}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", m.serveDiscovery)
	mux.HandleFunc("/authorize", m.serveAuthorize)
	mux.HandleFunc("/token", m.serveToken)
	mux.HandleFunc("/jwks", m.serveJWKS)
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

// loginWiring returns the provider registry and login-state codec an IAM Admin
// test harness passes to LoginHandler/CallbackHandler, with this mock as the
// only login provider, registered as "google" (the id the e2e assertions on
// user_external_identities.provider expect).
func (m *mockGoogleServer) loginWiring(t *testing.T, clientID, redirectURL string) (hydralogin.ProviderRegistry, hydralogin.LoginStateCodec) {
	t.Helper()
	provider, err := hydralogin.NewOIDCProvider(hydralogin.OIDCConfig{
		Issuer: m.server.URL, ClientID: clientID, ClientSecret: "e2e-client-secret",
		RedirectURL: redirectURL, AllowInsecure: true,
	})
	if err != nil {
		t.Fatalf("build mock oidc provider: %v", err)
	}
	t.Cleanup(provider.Close)
	return staticProviderRegistry{"google": provider}, newLoginStateCodec(t)
}

// staticProviderRegistry is a fixed hydralogin.ProviderRegistry.
type staticProviderRegistry map[string]hydralogin.Provider

func (r staticProviderRegistry) Provider(_ context.Context, id string) (hydralogin.Provider, error) {
	if p, ok := r[id]; ok {
		return p, nil
	}
	return nil, hydralogin.ErrProviderNotFound
}

func (r staticProviderRegistry) Enabled(context.Context) ([]hydralogin.ProviderInfo, error) {
	var out []hydralogin.ProviderInfo
	for id := range r {
		out = append(out, hydralogin.ProviderInfo{ID: id, Type: "oidc", DisplayName: id})
	}
	return out, nil
}

func (m *mockGoogleServer) serveDiscovery(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"issuer":                 m.server.URL,
		"authorization_endpoint": m.server.URL + "/authorize",
		"token_endpoint":         m.server.URL + "/token",
		"jwks_uri":               m.server.URL + "/jwks",
	})
}

// serveAuthorize plays the part of a browser that is already signed in at the
// IdP: it remembers the request's nonce under a fresh code and redirects to
// redirect_uri with that code and the request's state.
func (m *mockGoogleServer) serveAuthorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
		http.Error(w, "authorization request is missing PKCE or nonce", http.StatusBadRequest)
		return
	}
	code := b64url([]byte(time.Now().Format(time.RFC3339Nano) + q.Get("state")))
	m.mu.Lock()
	m.codes[code] = q.Get("nonce")
	m.mu.Unlock()
	target := q.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
	http.Redirect(w, r, target, http.StatusFound)
}

// serveToken returns a freshly signed ID token for the configured
// subject/email, bound to the nonce the code was issued for.
func (m *mockGoogleServer) serveToken(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	nonce, ok := m.codes[r.FormValue("code")]
	delete(m.codes, r.FormValue("code"))
	m.mu.Unlock()
	if !ok || r.FormValue("code_verifier") == "" {
		http.Error(w, "unknown code or missing PKCE verifier", http.StatusBadRequest)
		return
	}
	claims := jwt.MapClaims{
		"iss":            m.server.URL,
		"aud":            r.FormValue("client_id"),
		"sub":            m.subject,
		"email":          m.email,
		"email_verified": true,
		"nonce":          nonce,
		"exp":            time.Now().Add(5 * time.Minute).Unix(),
		"iat":            time.Now().Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = mockGoogleKeyID
	signed, err := token.SignedString(m.key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signed})
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// serveJWKS mirrors the JWK shape forwardauth's own test JWKS server uses
// (services/iam/authz/forwardauth/jwks_test.go), reused here because
// hydralogin.OIDCProvider consumes a standard JWK Set the same
// way forwardauth.NewJWKSVerifier does.
func (m *mockGoogleServer) serveJWKS(w http.ResponseWriter, r *http.Request) {
	pub := &m.key.PublicKey
	eBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(eBytes, uint64(pub.E))
	for len(eBytes) > 1 && eBytes[0] == 0 {
		eBytes = eBytes[1:]
	}

	jwk := map[string]any{
		"kty": "RSA",
		"use": "sig",
		"alg": "RS256",
		"kid": mockGoogleKeyID,
		"n":   b64url(pub.N.Bytes()),
		"e":   b64url(eBytes),
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk}})
}
